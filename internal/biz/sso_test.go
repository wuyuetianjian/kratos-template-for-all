package biz

import (
	"context"
	"testing"

	kerrors "github.com/go-kratos/kratos/v3/errors"
)

func TestTestSSOProviderRejectsNonLDAP(t *testing.T) {
	uc := &UseCase{}
	_, err := uc.TestSSOProvider(context.Background(), &TestSSOProvider{
		Type:     string(SSOTypeOIDC),
		Username: "alice",
		Password: "password",
	})
	if !kerrors.IsBadRequest(err) {
		t.Fatalf("TestSSOProvider() error = %v, want bad request", err)
	}
}

func TestTestSSOProviderRequiresCredentials(t *testing.T) {
	uc := &UseCase{}
	_, err := uc.TestSSOProvider(context.Background(), &TestSSOProvider{
		Type: string(SSOTypeLDAP),
	})
	if !kerrors.IsBadRequest(err) {
		t.Fatalf("TestSSOProvider() error = %v, want bad request", err)
	}
}
