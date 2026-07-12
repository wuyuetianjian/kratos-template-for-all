package server

import (
	"net/http/httptest"
	"testing"
)

func TestValidRedirectURI(t *testing.T) {
	origin := "http://localhost:5173"
	if !validRedirectURI("http://localhost:5173/admin", origin) {
		t.Fatal("validRedirectURI() rejected same-origin redirect")
	}
	if !validRedirectURI("/admin", origin) {
		t.Fatal("validRedirectURI() rejected relative redirect")
	}
	if validRedirectURI("http://example.com/admin", origin) {
		t.Fatal("validRedirectURI() accepted cross-origin redirect")
	}
}

func TestSSOCallbackOriginAllowsFrontendBehindProxy(t *testing.T) {
	req := httptest.NewRequest("GET", "http://localhost:8000/v1/sso/login/2?callback_origin=http%3A%2F%2Flocalhost%3A5173", nil)
	redirectURI := "http://localhost:5173/admin"

	callbackOrigin := ssoCallbackOrigin(req, redirectURI)
	if callbackOrigin != "http://localhost:5173" {
		t.Fatalf("callbackOrigin = %q, want frontend origin", callbackOrigin)
	}
	if !validRedirectURI(redirectURI, callbackOrigin) {
		t.Fatal("redirectURI should be valid for callback_origin")
	}
}

func TestForbiddenURLUsesRedirectOrigin(t *testing.T) {
	got := forbiddenURL("http://localhost:5173/admin", "http://localhost:8000", "disabled")
	if got != "http://localhost:5173/403?reason=disabled" {
		t.Fatalf("forbiddenURL() = %q, want frontend forbidden URL", got)
	}
}
