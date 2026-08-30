package weborigin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

func TestNormalizeOrigin(t *testing.T) {
	got, err := Normalize("HTTPS://API.Example.COM/")
	if err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if got != "https://api.example.com" {
		t.Fatalf("Normalize() = %q, want canonical origin", got)
	}

	for _, raw := range []string{
		"https://api.example.com/path",
		"https://api.example.com?x=1",
		"javascript:alert(1)",
		"//api.example.com",
		"https://user@api.example.com",
	} {
		if _, err := Normalize(raw); err == nil {
			t.Fatalf("Normalize(%q) succeeded, want error", raw)
		}
	}
}

func TestAllowsRedirectUsesConfiguredTrustedOrigins(t *testing.T) {
	policy := newTestPolicy(t)

	if !policy.AllowsRedirect("https://app.example.com/admin", "https://evil.example.com") {
		t.Fatal("AllowsRedirect() rejected configured frontend origin")
	}
	if !policy.AllowsRedirect("https://api.example.com/admin", "https://evil.example.com") {
		t.Fatal("AllowsRedirect() rejected configured backend public origin")
	}
	if policy.AllowsRedirect("https://evil.example.com/admin", "https://evil.example.com") {
		t.Fatal("AllowsRedirect() accepted request-origin fallback despite explicit config")
	}
	if policy.AllowsRedirect("/admin", "https://app.example.com") {
		t.Fatal("AllowsRedirect() accepted relative URL")
	}
}

func TestAllowsRedirectFallsBackToRequestOriginOnlyWithoutConfig(t *testing.T) {
	policy, err := New(&conf.Server{Http: &conf.Server_HTTP{}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if !policy.AllowsRedirect("http://localhost:5173/admin", "http://localhost:5173") {
		t.Fatal("AllowsRedirect() rejected same request origin without explicit config")
	}
	if policy.AllowsRedirect("http://example.com/admin", "http://localhost:5173") {
		t.Fatal("AllowsRedirect() accepted different request origin")
	}
}

func TestPublicAndDefaultFrontendOrigin(t *testing.T) {
	policy := newTestPolicy(t)
	req := httptest.NewRequest(http.MethodGet, "http://internal:8000/v1/sso/login/1", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "forwarded.example.com")

	if got := policy.PublicOrigin(req); got != "https://api.example.com" {
		t.Fatalf("PublicOrigin() = %q, want configured public origin", got)
	}
	if got := policy.DefaultFrontendURL("admin", req); got != "https://app.example.com/admin" {
		t.Fatalf("DefaultFrontendURL() = %q, want trusted frontend URL", got)
	}
}

func TestRequestOriginUsesFirstForwardedValue(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://internal:8000/", nil)
	req.Header.Set("X-Forwarded-Proto", "https, http")
	req.Header.Set("X-Forwarded-Host", "api.example.com, internal:8000")

	if got := RequestOrigin(req); got != "https://api.example.com" {
		t.Fatalf("RequestOrigin() = %q, want first forwarded origin", got)
	}
}

func TestCORSFilterAllowsConfiguredOrigin(t *testing.T) {
	policy := newTestPolicy(t)
	nextCalled := false
	handler := policy.CORSFilter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequest(http.MethodOptions, "/v1/users", nil)
	req.Header.Set("Origin", "https://app.example.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if nextCalled {
		t.Fatal("CORS preflight called next handler")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("Access-Control-Allow-Origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("Access-Control-Allow-Credentials = %q, want empty", got)
	}
}

func TestCORSFilterRejectsUnknownPreflight(t *testing.T) {
	policy := newTestPolicy(t)
	handler := policy.CORSFilter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unknown preflight called next handler")
	}))

	req := httptest.NewRequest(http.MethodOptions, "/v1/users", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want empty", got)
	}
}

func TestCORSFilterPassesAllowedRequest(t *testing.T) {
	policy := newTestPolicy(t)
	handler := policy.CORSFilter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequest(http.MethodGet, "/v1/users", nil)
	req.Header.Set("Origin", "https://app.example.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("Access-Control-Allow-Origin = %q", got)
	}
}

func newTestPolicy(t *testing.T) *Policy {
	t.Helper()
	policy, err := New(&conf.Server{Http: &conf.Server_HTTP{
		PublicUrl:      "https://api.example.com",
		AllowedOrigins: []string{"https://app.example.com"},
	}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return policy
}
