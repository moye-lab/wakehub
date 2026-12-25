package wol

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

var macRegex = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}([0-9A-Fa-f]{2})$`)

// MagicPacket 标准 102 字节 WOL 魔术包 (6 字节 0xFF + 16 次 6 字节 MAC)
type MagicPacket [102]byte

// ValidateMAC 校验并规范化 MAC 地址为大写冒号分隔格式
func ValidateMAC(mac string) (string, error) {
	cleaned := strings.TrimSpace(mac)
	if !macRegex.MatchString(cleaned) {
		return "", fmt.Errorf("invalid MAC address format: %s", mac)
	}
	normalized := strings.ToUpper(strings.ReplaceAll(cleaned, "-", ":"))
	return normalized, nil
}

// BuildMagicPacket 构建标准 IEEE 802.3 WOL 魔术包
func BuildMagicPacket(mac string) (MagicPacket, error) {
	var packet MagicPacket
	normalized, err := ValidateMAC(mac)
	if err != nil {
		return packet, err
	}
	hwAddr, err := net.ParseMAC(normalized)
	if err != nil || len(hwAddr) != 6 {
		return packet, errors.New("failed to parse 6-byte hardware MAC address")
	}

	// 前 6 字节填充 0xFF 同步流
	for i := 0; i < 6; i++ {
		packet[i] = 0xFF
	}
	// 重复 16 次目标 MAC 地址
	for i := 1; i <= 16; i++ {
		copy(packet[i*6:(i+1)*6], hwAddr)
	}
	return packet, nil
}

type SendOptions struct {
	MAC              string
	BroadcastAddress string
	Port             int
	Count            int
	Interval         time.Duration
}

// rfc1918Nets 是广播地址基线允许的私有 IPv4 网段（与 sleep 包
// 同一基线；不用 net.IP.IsPrivate，它把 CGNAT 100.64/10 也算私有）。
var rfc1918Nets = []*net.IPNet{
	{IP: net.ParseIP("10.0.0.0"), Mask: net.CIDRMask(8, 32)},
	{IP: net.ParseIP("172.16.0.0"), Mask: net.CIDRMask(12, 32)},
	{IP: net.ParseIP("192.168.0.0"), Mask: net.CIDRMask(16, 32)},
	{IP: net.ParseIP("127.0.0.0"), Mask: net.CIDRMask(8, 32)},
}

// ValidateBroadcastAddress 是 Agent 侧广播地址基线校验（v0.4.4）：
// 空串（默认有限广播）与 255.255.255.255 放行；其余须为 RFC1918
// 私有或回环 IPv4，公网地址拒绝。网段 scope 校验在服务端下发前
// 做（sleep.ValidateBroadcastForDispatch，含多管理网段时拒绝有限
// 广播、要求定向广播），此处只兜基线，防旧/异常服务端把魔术包
// 发往公网；Agent 本地不知道管理网段划分，不在此重复判定。
func ValidateBroadcastAddress(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" || addr == "255.255.255.255" {
		return nil
	}
	ip := net.ParseIP(addr)
	if ip == nil || ip.To4() == nil {
		return fmt.Errorf("广播地址无效，应为合法 IPv4 地址: %s", addr)
	}
	ip = ip.To4()
	for _, n := range rfc1918Nets {
		if n.Contains(ip) {
			return nil
		}
	}
	return fmt.Errorf("广播地址 %s 不是私有 IPv4 地址，已拒绝发送", addr)
}

// Send 发送 WOL 魔术包，支持多次重发与 Context 超时控制。
// 端口越界、广播地址非法时返回错误，不再静默钳制（修复 B-N11）；
// 重发间隔响应 ctx 取消。
func Send(ctx context.Context, opts SendOptions) error {
	packet, err := BuildMagicPacket(opts.MAC)
	if err != nil {
		return err
	}
	if err := ValidateBroadcastAddress(opts.BroadcastAddress); err != nil {
		return err
	}
	if strings.TrimSpace(opts.BroadcastAddress) == "" {
		opts.BroadcastAddress = "255.255.255.255"
	}
	if opts.Port <= 0 || opts.Port > 65535 {
		return fmt.Errorf("WOL 端口超出范围 1-65535: %d", opts.Port)
	}
	if opts.Count <= 0 {
		opts.Count = 3
	}
	if opts.Interval <= 0 {
		opts.Interval = 150 * time.Millisecond
	}

	targetAddr := fmt.Sprintf("%s:%d", opts.BroadcastAddress, opts.Port)
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "udp4", targetAddr)
	if err != nil {
		return fmt.Errorf("dial udp %s failed: %w", targetAddr, err)
	}
	defer conn.Close()

	for i := 0; i < opts.Count; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
			return err
		}
		n, err := conn.Write(packet[:])
		if err != nil {
			return fmt.Errorf("write magic packet attempt %d failed: %w", i+1, err)
		}
		if n != len(packet) {
			return fmt.Errorf("incomplete magic packet write: %d/%d", n, len(packet))
		}
		if i < opts.Count-1 {
			// 重发间隔响应 ctx 取消（修复 B-N11：原 time.Sleep 不监听 ctx）。
			timer := time.NewTimer(opts.Interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}
