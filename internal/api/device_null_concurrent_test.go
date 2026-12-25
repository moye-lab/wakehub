package api

import (
	"net/http"
	"sync"
	"testing"
)

// WH-003：部分更新拒绝 JSON null（字符串/整数/bool/多字段混合），
// 且数据库记录保持原样；enabled:null 不得静默变 false。
func TestUpdateDeviceRejectsNull(t *testing.T) {
	srv, handler, _ := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	id := createDeviceViaAPI(t, handler, cookie,
		`{"name":"LAN-29","mac":"AA:BB:CC:DD:EE:01","ip":"192.168.1.29","agent_id":"agent-home-lan","device_type":"pc","status_method":"ping"}`)
	for _, body := range []string{
		`{"name":"Desk","ip":null}`,
		`{"ip":null}`,
		`{"wol_port":null}`,
		`{"status_port":1234,"ssh_port":null}`,
		`{"enabled":null}`,
		`{"ssh_use_sudo":null}`,
		`{"name":null,"remark":"x"}`,
	} {
		rec := doAPI(t, handler, cookie, http.MethodPut, "/api/v1/devices/"+id, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("null 更新应 400，body=%s got %d: %s", body, rec.Code, rec.Body.String())
		}
	}
	d, err := srv.repo.GetDevice(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "LAN-29" || d.IP != "192.168.1.29" || !d.IsEnabled() {
		t.Fatalf("null 拒绝后记录应保持原样，got name=%s ip=%s enabled=%v", d.Name, d.IP, d.IsEnabled())
	}
	// 正常部分更新与显式空字符串清空仍可用。
	rec := doAPI(t, handler, cookie, http.MethodPut, "/api/v1/devices/"+id, `{"name":"Desk","remark":""}`)
	if rec.Code != http.StatusOK || dataOf(t, rec)["name"] != "Desk" {
		t.Fatalf("正常更新应 200，got %d: %s", rec.Code, rec.Body.String())
	}
}

// WH-004：并发部分更新改不同字段，两项修改都保留（handler 串行化
// 读-合并-写）。多轮并发放大竞态窗口。
func TestUpdateDeviceConcurrentNoLostUpdate(t *testing.T) {
	srv, handler, _ := setupM3Server(t)
	cookie := loginCookie(t, handler)
	_ = createApprovedAgent(t, srv, "agent-home-lan")
	id := createDeviceViaAPI(t, handler, cookie,
		`{"name":"LAN-29","mac":"AA:BB:CC:DD:EE:01","ip":"192.168.1.29","agent_id":"agent-home-lan","device_type":"pc","status_method":"ping"}`)
	for round := 0; round < 20; round++ {
		var wg sync.WaitGroup
		codes := make([]int, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			codes[0] = doAPI(t, handler, cookie, http.MethodPut, "/api/v1/devices/"+id, `{"name":"CONCURRENT"}`).Code
		}()
		go func() {
			defer wg.Done()
			codes[1] = doAPI(t, handler, cookie, http.MethodPut, "/api/v1/devices/"+id, `{"remark":"kept"}`).Code
		}()
		wg.Wait()
		if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
			t.Fatalf("round %d 并发更新应均 200，got %v", round, codes)
		}
		d, err := srv.repo.GetDevice(id)
		if err != nil {
			t.Fatal(err)
		}
		if d.Name != "CONCURRENT" || d.Remark != "kept" {
			t.Fatalf("round %d 丢失更新：name=%s remark=%s", round, d.Name, d.Remark)
		}
	}
}
