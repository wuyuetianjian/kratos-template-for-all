package biz

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
)

// SSOProviderType enumerates supported identity provider protocols.
type SSOProviderType string

const (
	SSOTypeOAuth1 SSOProviderType = "oauth1"
	SSOTypeOAuth2 SSOProviderType = "oauth2"
	SSOTypeOIDC   SSOProviderType = "oidc"
	SSOTypeSAML1  SSOProviderType = "saml1"
	SSOTypeSAML2  SSOProviderType = "saml2"
	SSOTypeLDAP   SSOProviderType = "ldap"
)

type SSOProviderRepo interface {
	ListSSOProviders(context.Context, bool) ([]SSOProvider, error)
	GetSSOProvider(context.Context, int64) (*SSOProvider, error)
	CreateSSOProvider(context.Context, *CreateSSOProvider) (*SSOProvider, error)
	UpdateSSOProvider(context.Context, *UpdateSSOProvider) (*SSOProvider, error)
	DeleteSSOProvider(context.Context, int64) error
}

type SSOProvider struct {
	ID        int64
	Name      string
	Type      string
	Enabled   bool
	Icon      string
	SortOrder int32
	Config    map[string]string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type CreateSSOProvider struct {
	Name      string
	Type      string
	Enabled   bool
	Icon      string
	SortOrder int32
	Config    map[string]string
}

type UpdateSSOProvider struct {
	ID        int64
	Name      string
	Enabled   bool
	Icon      string
	SortOrder int32
	Config    map[string]string
}

type TestSSOProvider struct {
	Type     string
	Config   map[string]string
	Username string
	Password string
}

type TestSSOProviderResult struct {
	Success     bool
	DisplayName string
	Message     string
}

func (uc *UseCase) ListSSOProviders(ctx context.Context, includeDisabled bool) ([]SSOProvider, error) {
	return uc.ssoRepo.ListSSOProviders(ctx, includeDisabled)
}

func (uc *UseCase) GetSSOProvider(ctx context.Context, id int64) (*SSOProvider, error) {
	return uc.ssoRepo.GetSSOProvider(ctx, id)
}

func (uc *UseCase) CreateSSOProvider(ctx context.Context, in *CreateSSOProvider) (*SSOProvider, error) {
	return uc.ssoRepo.CreateSSOProvider(ctx, in)
}

func (uc *UseCase) UpdateSSOProvider(ctx context.Context, in *UpdateSSOProvider) (*SSOProvider, error) {
	return uc.ssoRepo.UpdateSSOProvider(ctx, in)
}

func (uc *UseCase) TestSSOProvider(ctx context.Context, in *TestSSOProvider) (*TestSSOProviderResult, error) {
	if in.Type != string(SSOTypeLDAP) {
		return nil, errors.BadRequest(reasonInvalidArgument, "only LDAP providers support direct account testing")
	}
	if strings.TrimSpace(in.Username) == "" || in.Password == "" {
		return nil, errors.BadRequest(reasonInvalidArgument, "test username and password are required")
	}
	displayName, err := ldapAuthenticate(&SSOProvider{Type: in.Type, Config: in.Config}, in.Username, in.Password)
	if err != nil {
		return nil, errors.BadRequest(reasonUnauthorized, "sso provider test failed: "+err.Error())
	}
	return &TestSSOProviderResult{Success: true, DisplayName: displayName, Message: "test passed"}, nil
}

func (uc *UseCase) DeleteSSOProvider(ctx context.Context, id int64) error {
	return uc.ssoRepo.DeleteSSOProvider(ctx, id)
}

func ssoLoginSource(provider *SSOProvider) string {
	if provider == nil {
		return ""
	}
	name := strings.TrimSpace(provider.Name)
	protocol := strings.ToUpper(strings.TrimSpace(provider.Type))
	if name == "" {
		name = protocol
	}
	if protocol == "" {
		return name
	}
	return name + " (" + protocol + ")"
}
