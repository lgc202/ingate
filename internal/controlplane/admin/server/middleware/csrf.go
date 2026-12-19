package middleware

import (
	"net"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

const (
	// BrowserHeader 标识由 Web 控制台浏览器发出的请求。
	BrowserHeader = "X-Ingate-Browser"
	// SessionCookie 保存控制台浏览器 HttpOnly 会话 Cookie 名称。
	SessionCookie = "ingate_session"
)

var errBrowserOriginForbidden = errorsx.New(http.StatusForbidden, "AUTH_BROWSER_ORIGIN", "browser request origin forbidden")

// CSRF 防止第三方恶意网站借用浏览器自动附带的登录 Cookie（ingate_session）伪造后台写请求。
//
// 为什么需要这个中间件：
//   - 控制台为了防 XSS 偷走管理员 Token，把登录态放在 HttpOnly Cookie 里而不是 localStorage；
//   - 用了 Cookie 后，就算后端没开 CORS，恶意网页里的表单或 no-cors 请求依然会被浏览器自动带上 Cookie 打到后端；
//   - CLI / 脚本走 Authorization: Bearer（不带 Cookie 也不带 X-Ingate-Browser），不会经过这里的拦截。
func CSRF() gin.HandlerFunc {
	// 标准库按浏览器强制附带的 Sec-Fetch-Site 头拦截跨站请求。
	protection := http.NewCrossOriginProtection()

	return func(c *gin.Context) {
		r := c.Request
		cookies := r.CookiesNamed(SessionCookie)
		isBrowser := r.Header.Get(BrowserHeader) == "1" || len(cookies) > 0
		if !isBrowser {
			c.Next()
			return
		}

		// 禁止浏览器缓存带登录态的接口响应。
		c.Header("Cache-Control", "no-store")

		// 1. 拒绝重复同名 Cookie 或同时带 Cookie 与 Authorization，避免凭据歧义；
		// 2. 用标准库拦掉跨站请求（如 Sec-Fetch-Site: cross-site）；
		// 3. 写请求（非 GET/HEAD/OPTIONS）额外要求自定义头 X-Ingate-Browser: 1 且 Origin 同源，
		//    跨站表单和 no-cors 请求无法伪造自定义头。
		isWrite := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if len(cookies) > 1 || r.Header.Get(authorizationHeader) != "" ||
			protection.Check(r) != nil ||
			(isWrite && (r.Header.Get(BrowserHeader) != "1" || !sameBrowserOrigin(r))) {
			core.WriteResponse(c, nil, errBrowserOriginForbidden)
			return
		}

		c.Next()
	}
}

func sameBrowserOrigin(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) != 1 {
		return false
	}

	origin, err := url.Parse(values[0])
	if err != nil || origin.User != nil || origin.Host != r.Host || origin.Path != "" ||
		origin.RawQuery != "" || origin.Fragment != "" {
		return false
	}

	if origin.Scheme == "https" {
		return true
	}

	// 线上必须 HTTPS；只有本机开发（localhost / 回环 IP）允许 HTTP Origin，不信任 X-Forwarded-*。
	host := origin.Hostname()
	ip := net.ParseIP(host)

	return origin.Scheme == "http" && (host == "localhost" || (ip != nil && ip.IsLoopback()))
}
