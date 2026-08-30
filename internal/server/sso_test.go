package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/weborigin"
)

func TestForbiddenURLUsesRedirectOrigin(t *testing.T) {
	got := forbiddenURL("http://localhost:5173/admin", "http://localhost:8000", "disabled")
	if got != "http://localhost:5173/403?reason=disabled" {
		t.Fatalf("forbiddenURL() = %q, want frontend forbidden URL", got)
	}
}

func TestSSOLogoutCallbackRejectsUntrustedRelayState(t *testing.T) {
	origins := newServerTestOriginPolicy(t)
	handler := newSSOLogoutCallbackHandler(nil, origins)
	req := httptest.NewRequest(http.MethodGet, "/v1/sso/slo/1?RelayState="+biz.EncodeSAMLRelayState("https://evil.example.com/login"), nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://app.example.com/login" {
		t.Fatalf("Location = %q, want trusted frontend login", got)
	}
}

func TestSSOLogoutCallbackAllowsTrustedRelayState(t *testing.T) {
	origins := newServerTestOriginPolicy(t)
	handler := newSSOLogoutCallbackHandler(nil, origins)
	req := httptest.NewRequest(http.MethodGet, "/v1/sso/slo/1?RelayState="+biz.EncodeSAMLRelayState("https://app.example.com/login"), nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://app.example.com/login" {
		t.Fatalf("Location = %q, want trusted relay state", got)
	}
}

func newServerTestOriginPolicy(t *testing.T) *weborigin.Policy {
	t.Helper()
	policy, err := weborigin.New(&conf.Server{Http: &conf.Server_HTTP{
		PublicUrl:      "https://api.example.com",
		AllowedOrigins: []string{"https://app.example.com"},
	}})
	if err != nil {
		t.Fatalf("weborigin.New() error = %v", err)
	}
	return policy
}
