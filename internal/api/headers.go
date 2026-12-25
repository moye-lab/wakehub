package api

import "net/http"

// contentSecurityPolicy 是前端页面的内容安全策略（v0.4.3）。
//
// 前端是同源 SPA，不加载任何第三方资源，所以策略可以很严：
//   - script-src 'self'：只允许同源脚本（主题初始化脚本已移到 /theme-init.js，
//     不再使用内联 <script>）；
//   - style-src 允许 'unsafe-inline'：Vue 的 :style 绑定与 xterm 会写内联样式；
//   - connect-src 'self'：同源 fetch 与同源 WebSocket（终端）；
//   - frame-ancestors 'none'：禁止被任何页面嵌入（防点击劫持——这个站能开 SSH 终端）。
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"font-src 'self' data:; " +
	"connect-src 'self'; " +
	"worker-src 'self'; " +
	"manifest-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'"

// setSecurityHeaders 给每个响应加上基础安全响应头。HSTS 只在请求本身是
// HTTPS（含可信代理的 X-Forwarded-Proto）或显式开启 Secure Cookie 时才发：
// 纯 HTTP 局域网部署发 HSTS 没有意义（浏览器会忽略），发了反而容易误导。
func (s *Server) setSecurityHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", contentSecurityPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if s.cookieSecure(r) {
		h.Set("Strict-Transport-Security", "max-age=15552000")
	}
}
