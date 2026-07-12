package biz

import (
	"testing"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

func TestOIDCStateRoundTripAndTamper(t *testing.T) {
	uc := &UseCase{confData: &conf.Data{Api: &conf.Data_API{JwtKey: "test-key"}}}

	state, err := uc.signOIDCState("http://localhost:5173/admin", "http://localhost:5173/v1/sso/callback/2")
	if err != nil {
		t.Fatalf("signOIDCState() error = %v", err)
	}
	redirectURI, callbackURL, err := uc.parseOIDCState(state)
	if err != nil {
		t.Fatalf("parseOIDCState() error = %v", err)
	}
	if redirectURI != "http://localhost:5173/admin" {
		t.Fatalf("redirectURI = %q, want frontend admin URL", redirectURI)
	}
	if callbackURL != "http://localhost:5173/v1/sso/callback/2" {
		t.Fatalf("callbackURL = %q, want frontend callback URL", callbackURL)
	}

	tampered := state[:len(state)-1] + "x"
	if _, _, err := uc.parseOIDCState(tampered); err == nil {
		t.Fatal("parseOIDCState() succeeded for tampered state")
	}
}
