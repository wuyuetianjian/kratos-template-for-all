package biz

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"golang.org/x/oauth2"
)

type oidcDiscovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserInfoEndpoint      string `json:"userinfo_endpoint"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

// OIDCLogoutURL builds the RP-initiated logout (end_session) URL that terminates
// the IdP session and returns the browser to postLogoutRedirect.
func (uc *UseCase) OIDCLogoutURL(ctx context.Context, providerID int64, postLogoutRedirect string) (string, error) {
	provider, err := uc.ssoRepo.GetSSOProvider(ctx, providerID)
	if err != nil {
		return "", err
	}
	discovery, err := oidcDiscover(ctx, provider.Config)
	if err != nil {
		return "", err
	}
	if discovery.EndSessionEndpoint == "" {
		return "", nil
	}
	u, err := url.Parse(discovery.EndSessionEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("client_id", provider.Config["client_id"])
	if postLogoutRedirect != "" {
		q.Set("post_logout_redirect_uri", postLogoutRedirect)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type oidcState struct {
	Redirect string `json:"redirect"`
	Callback string `json:"callback"`
	Nonce    string `json:"nonce"`
	MAC      string `json:"mac"`
}

func (uc *UseCase) OIDCAuthURL(ctx context.Context, providerID int64, callbackURL, redirectURI string) (string, error) {
	provider, err := uc.enabledOIDCProvider(ctx, providerID)
	if err != nil {
		return "", err
	}
	discovery, err := oidcDiscover(ctx, provider.Config)
	if err != nil {
		return "", err
	}
	state, err := uc.signOIDCState(redirectURI, callbackURL)
	if err != nil {
		return "", err
	}
	conf := oidcOAuthConfig(provider.Config, discovery, callbackURL)
	return conf.AuthCodeURL(state, oauth2.AccessTypeOnline), nil
}

func (uc *UseCase) CompleteOIDCLogin(ctx context.Context, providerID int64, callbackURL, code, state string) (*LoginResult, string, error) {
	redirectURI, stateCallbackURL, err := uc.parseOIDCState(state)
	if err != nil {
		return nil, "", err
	}
	provider, err := uc.enabledOIDCProvider(ctx, providerID)
	if err != nil {
		return nil, "", err
	}
	discovery, err := oidcDiscover(ctx, provider.Config)
	if err != nil {
		return nil, "", err
	}
	if stateCallbackURL != "" {
		callbackURL = stateCallbackURL
	}
	conf := oidcOAuthConfig(provider.Config, discovery, callbackURL)
	token, err := conf.Exchange(ctx, code)
	if err != nil {
		return nil, "", errors.Unauthorized(reasonUnauthorized, "oidc token exchange failed")
	}
	claims, err := oidcUserInfo(ctx, discovery.UserInfoEndpoint, token.AccessToken)
	if err != nil {
		return nil, "", err
	}
	username := oidcClaim(claims, firstNonEmpty(provider.Config["user_attr_username"], provider.Config["username_claim"], "preferred_username"))
	if username == "" {
		username = firstNonEmpty(oidcClaim(claims, "email"), oidcClaim(claims, "sub"))
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, "", errors.Unauthorized(reasonUnauthorized, "oidc userinfo does not contain a username")
	}
	displayName := firstNonEmpty(oidcClaim(claims, firstNonEmpty(provider.Config["user_attr_name"], "name")), username)
	email := oidcClaim(claims, firstNonEmpty(provider.Config["user_attr_email"], "email"))
	user, err := uc.authRepo.UpsertExternalUser(ctx, username, displayName, strings.TrimSpace(email), string(SSOTypeOIDC))
	if err != nil {
		return nil, "", err
	}
	if user.Disabled {
		return nil, redirectURI, errors.Forbidden(reasonUserDisabled, "user is disabled")
	}
	_, roles, err := uc.authRepo.EffectivePermissions(ctx, user.ID)
	if err != nil {
		return nil, "", err
	}
	signed, err := uc.signToken(user)
	if err != nil {
		return nil, "", err
	}
	user.Roles = roles
	return &LoginResult{Token: signed, User: user, LoginSource: ssoLoginSource(provider)}, redirectURI, nil
}

func (uc *UseCase) enabledOIDCProvider(ctx context.Context, providerID int64) (*SSOProvider, error) {
	provider, err := uc.ssoRepo.GetSSOProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if !provider.Enabled {
		return nil, errors.NotFound(reasonNotFound, "sso provider not found")
	}
	if provider.Type != string(SSOTypeOIDC) {
		return nil, errors.BadRequest(reasonInvalidArgument, "sso provider is not oidc")
	}
	return provider, nil
}

func (uc *UseCase) signOIDCState(redirectURI, callbackURL string) (string, error) {
	if strings.TrimSpace(redirectURI) == "" {
		redirectURI = "/admin"
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return "", err
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes)
	payload := oidcState{Redirect: redirectURI, Callback: callbackURL, Nonce: nonce}
	payload.MAC = uc.oidcStateMAC(payload.Redirect, payload.Callback, payload.Nonce)
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(encoded), nil
}

func (uc *UseCase) parseOIDCState(raw string) (string, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", "", errors.Unauthorized(reasonUnauthorized, "invalid oidc state")
	}
	var payload oidcState
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return "", "", errors.Unauthorized(reasonUnauthorized, "invalid oidc state")
	}
	expected := uc.oidcStateMAC(payload.Redirect, payload.Callback, payload.Nonce)
	if !hmac.Equal([]byte(payload.MAC), []byte(expected)) {
		return "", "", errors.Unauthorized(reasonUnauthorized, "invalid oidc state")
	}
	return payload.Redirect, payload.Callback, nil
}

func (uc *UseCase) oidcStateMAC(redirectURI, callbackURL, nonce string) string {
	key := uc.confData.GetApi().GetJwtKey()
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(redirectURI))
	mac.Write([]byte{0})
	mac.Write([]byte(callbackURL))
	mac.Write([]byte{0})
	mac.Write([]byte(nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func oidcDiscover(ctx context.Context, config map[string]string) (*oidcDiscovery, error) {
	issuer := strings.TrimRight(firstNonEmpty(config["issuer"], config["issuer_url"]), "/")
	if issuer == "" {
		return nil, errors.BadRequest(reasonInvalidArgument, "oidc issuer is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.BadRequest(reasonInvalidArgument, "oidc discovery failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.BadRequest(reasonInvalidArgument, "oidc discovery failed")
	}
	var discovery oidcDiscovery
	if err := json.NewDecoder(resp.Body).Decode(&discovery); err != nil {
		return nil, err
	}
	if discovery.AuthorizationEndpoint == "" || discovery.TokenEndpoint == "" || discovery.UserInfoEndpoint == "" {
		return nil, errors.BadRequest(reasonInvalidArgument, "oidc discovery metadata is incomplete")
	}
	return &discovery, nil
}

func oidcOAuthConfig(config map[string]string, discovery *oidcDiscovery, callbackURL string) *oauth2.Config {
	scopes := strings.Fields(firstNonEmpty(config["scopes"], "openid profile email"))
	if !slicesContains(scopes, "openid") {
		scopes = append([]string{"openid"}, scopes...)
	}
	return &oauth2.Config{
		ClientID:     config["client_id"],
		ClientSecret: config["client_secret"],
		RedirectURL:  callbackURL,
		Scopes:       scopes,
		Endpoint: oauth2.Endpoint{
			AuthURL:  discovery.AuthorizationEndpoint,
			TokenURL: discovery.TokenEndpoint,
		},
	}
}

func oidcUserInfo(ctx context.Context, endpoint, accessToken string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.Unauthorized(reasonUnauthorized, "oidc userinfo failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.Unauthorized(reasonUnauthorized, "oidc userinfo failed")
	}
	var claims map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&claims); err != nil {
		return nil, err
	}
	return claims, nil
}

func oidcClaim(claims map[string]any, key string) string {
	value, ok := claims[key]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case float64, bool:
		return fmt.Sprint(typed)
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func slicesContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
