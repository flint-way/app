package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	agent2 "github.com/flint-way/core/agent"
)

func TestWithSecurityMiddleware(t *testing.T) {
	ag := agent2.NewAgent()
	srv := New(ag, "web")
	defer srv.Close()

	base := srv.WithHost(NoopHost{})
	h := srv.WithSecurity(base, SecurityOptions{
		APIToken:       "secret-token-123",
		AllowedOrigins: []string{"https://trusted.example.com"},
	})

	// 1. 静态首页无需 Token 放行
	reqRoot := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/", nil)
	recRoot := httptest.NewRecorder()
	h.ServeHTTP(recRoot, reqRoot)
	if recRoot.Code != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", recRoot.Code)
	}

	// 2. 恶意 Host（DNS Rebinding）被 403 拦截
	reqBadHost := httptest.NewRequest(http.MethodGet, "http://evil.com:8080/api/meta", nil)
	reqBadHost.Host = "evil.com:8080"
	recBadHost := httptest.NewRecorder()
	h.ServeHTTP(recBadHost, reqBadHost)
	if recBadHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback host, got %d", recBadHost.Code)
	}

	// 3. 恶意 Origin（CSRF）被 403 拦截
	reqBadOrigin := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/meta", nil)
	reqBadOrigin.Header.Set("Origin", "https://attacker.evil")
	recBadOrigin := httptest.NewRecorder()
	h.ServeHTTP(recBadOrigin, reqBadOrigin)
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted origin, got %d", recBadOrigin.Code)
	}

	// 4. 缺少 Token 返回 401
	reqNoTok := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/meta", nil)
	recNoTok := httptest.NewRecorder()
	h.ServeHTTP(recNoTok, reqNoTok)
	if recNoTok.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when token missing, got %d", recNoTok.Code)
	}

	// 5. Bearer Token + 环回 Origin 放行
	reqOK := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/meta", nil)
	reqOK.Header.Set("Origin", "http://localhost:5173")
	reqOK.Header.Set("Authorization", "Bearer secret-token-123")
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid bearer token & loopback origin, got %d", recOK.Code)
	}

	// 6. Query ?token= + 白名单 Origin 放行
	reqQuery := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/meta?token=secret-token-123", nil)
	reqQuery.Header.Set("Origin", "https://trusted.example.com")
	recQuery := httptest.NewRecorder()
	h.ServeHTTP(recQuery, reqQuery)
	if recQuery.Code != http.StatusOK {
		t.Fatalf("expected 200 with query token & allowed origin, got %d", recQuery.Code)
	}
}
