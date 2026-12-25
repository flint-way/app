package server

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// SecurityOptions 配置 Web 服务安全中间件策略。
type SecurityOptions struct {
	APIToken             string
	AllowedOrigins       []string
	AllowNonLoopbackHost bool
}

// IsLoopbackHost 判断主机名/IP 是否属于本机环回地址。
func IsLoopbackHost(host string) bool {
	h := extractHostname(host)
	if h == "" {
		return false
	}
	if strings.EqualFold(h, "localhost") || strings.EqualFold(h, "127.0.0.1") || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func extractHostname(hostport string) string {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(hostport, "[]")
}

// WithSecurity 为 /api/ 路由提供 Host 校验（防 DNS Rebinding）、Origin 校验（防 CSRF）与可选 Bearer Token 鉴权。
func (s *Server) WithSecurity(next http.Handler, opts SecurityOptions) http.Handler {
	allowedOrigins := make(map[string]bool, len(opts.AllowedOrigins))
	for _, o := range opts.AllowedOrigins {
		o = strings.ToLower(strings.TrimSpace(o))
		if o != "" {
			allowedOrigins[o] = true
		}
	}
	token := strings.TrimSpace(opts.APIToken)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		// 1. Host 校验（默认仅允许本机环回 Host，防 DNS Rebinding）
		if !opts.AllowNonLoopbackHost && !IsLoopbackHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]interface{}{
				"error": "拒绝非本机 Host 访问，如需开放局域网请显式配置 HOST",
			})
			return
		}

		// 2. Origin 校验（带 Origin 头时防跨站 CSRF）
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !isOriginAllowed(origin, r.Host, allowedOrigins) {
				writeJSON(w, http.StatusForbidden, map[string]interface{}{
					"error": "Origin 未被允许",
				})
				return
			}
		}

		// 3. 可选 API Token 鉴权
		if token != "" {
			provided := extractRequestToken(r)
			if subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]interface{}{
					"error": "未授权：缺少或无效的 API Token",
				})
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func isOriginAllowed(origin, reqHost string, allowSet map[string]bool) bool {
	if allowSet[strings.ToLower(origin)] {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if IsLoopbackHost(u.Host) {
		return true
	}
	reqHostname := strings.ToLower(extractHostname(reqHost))
	originHostname := strings.ToLower(extractHostname(u.Host))
	return reqHostname != "" && originHostname == reqHostname
}

func extractRequestToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if x := strings.TrimSpace(r.Header.Get("X-Axis-Token")); x != "" {
		return x
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}
