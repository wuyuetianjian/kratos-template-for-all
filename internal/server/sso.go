package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/weborigin"

	kerrors "github.com/go-kratos/kratos/v3/errors"
)

func newSSOLoginHandler(uc *biz.UseCase, origins *weborigin.Policy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		providerID, ok := ssoProviderID(r.URL.Path, "/v1/sso/login/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		redirectURI := r.URL.Query().Get("redirect_uri")
		if redirectURI == "" {
			redirectURI = origins.DefaultFrontendURL("/admin", r)
		}
		if !origins.AllowsRedirect(redirectURI, browserOrigin(r)) {
			http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
			return
		}
		callbackURL := origins.PublicOrigin(r) + fmt.Sprintf("/v1/sso/callback/%d", providerID)
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()

		provider, err := uc.GetSSOProvider(ctx, providerID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var authURL string
		switch provider.Type {
		case string(biz.SSOTypeSAML2), string(biz.SSOTypeSAML1):
			authURL, err = uc.SAMLAuthURL(ctx, providerID, callbackURL, redirectURI)
		default:
			authURL, err = uc.OIDCAuthURL(ctx, providerID, callbackURL, redirectURI)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, authURL, http.StatusFound)
	}
}

func newSSOCallbackHandler(uc *biz.UseCase, origins *weborigin.Policy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		providerID, ok := ssoProviderID(r.URL.Path, "/v1/sso/callback/")
		if !ok {
			http.NotFound(w, r)
			return
		}

		// SAML uses HTTP-POST binding; OIDC uses GET with code+state.
		if r.Method == http.MethodPost {
			handleSAMLCallback(w, r, uc, origins, providerID)
			return
		}

		// OIDC callback.
		if errText := r.URL.Query().Get("error"); errText != "" {
			http.Error(w, errText, http.StatusUnauthorized)
			return
		}
		code := r.URL.Query().Get("code")
		state := r.URL.Query().Get("state")
		if code == "" || state == "" {
			http.Error(w, "missing oidc code or state", http.StatusBadRequest)
			return
		}
		callbackURL := origins.PublicOrigin(r) + fmt.Sprintf("/v1/sso/callback/%d", providerID)
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		result, redirectURI, err := uc.CompleteOIDCLogin(ctx, providerID, callbackURL, code, state)
		if err != nil {
			if kerrors.IsForbidden(err) {
				if !origins.AllowsRedirect(redirectURI, browserOrigin(r)) {
					http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
					return
				}
				http.Redirect(w, r, forbiddenURL(redirectURI, browserOrigin(r), "disabled"), http.StatusFound)
				return
			}
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if !origins.AllowsRedirect(redirectURI, browserOrigin(r)) {
			http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
			return
		}
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if ip == "" {
			ip = r.RemoteAddr
		}
		browser, os := biz.ParseUserAgent(r.UserAgent())
		_ = uc.CreateSSOSession(ctx, biz.TokenHash(result.Token), ip, browser, os, result.User.ID, result.User.Username, result.LoginSource, providerID, result.SSONameID)
		uc.LogAuditEvent(ctx, "login", "session", result.User.Username, ip, "SSO OIDC login")
		http.Redirect(w, r, appendQuery(redirectURI, "sso_token", result.Token), http.StatusFound)
	}
}

func handleSAMLCallback(w http.ResponseWriter, r *http.Request, uc *biz.UseCase, origins *weborigin.Policy, providerID int64) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	samlResponse := r.PostFormValue("SAMLResponse")
	relayState := r.PostFormValue("RelayState")
	if samlResponse == "" {
		http.Error(w, "missing SAMLResponse", http.StatusBadRequest)
		return
	}
	// RelayState is base64url-encoded at login time (see biz.EncodeSAMLRelayState)
	// so the redirect binding signature verifies; decode it back to the URL here.
	redirectURI := biz.DecodeSAMLRelayState(relayState)
	if redirectURI == "" {
		redirectURI = origins.DefaultFrontendURL("/admin", r)
	}
	if !origins.AllowsRedirect(redirectURI, browserOrigin(r)) {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	// The ACS URL must byte-for-byte match the backend callback URL sent in the
	// AuthnRequest; it is independent from the frontend RelayState redirect.
	acsURL := origins.PublicOrigin(r) + fmt.Sprintf("/v1/sso/callback/%d", providerID)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	result, redirectURI, err := uc.CompleteSAMLLogin(ctx, providerID, acsURL, samlResponse, redirectURI)
	if err != nil {
		if kerrors.IsForbidden(err) {
			http.Redirect(w, r, forbiddenURL(redirectURI, browserOrigin(r), "disabled"), http.StatusFound)
			return
		}
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip == "" {
		ip = r.RemoteAddr
	}
	browser, os := biz.ParseUserAgent(r.UserAgent())
	_ = uc.CreateSSOSession(ctx, biz.TokenHash(result.Token), ip, browser, os, result.User.ID, result.User.Username, result.LoginSource, providerID, result.SSONameID)
	uc.LogAuditEvent(ctx, "login", "session", result.User.Username, ip, "SSO SAML login")
	http.Redirect(w, r, appendQuery(redirectURI, "sso_token", result.Token), http.StatusFound)
}

// newSSOLogoutCallbackHandler receives the IdP's SAML LogoutResponse after a
// single logout and redirects the browser back to the app. The local session is
// already invalidated at this point, so the response is not validated strictly.
func newSSOLogoutCallbackHandler(uc *biz.UseCase, origins *weborigin.Policy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = uc
		_ = r.ParseForm()
		// RelayState carries the app login URL encoded at logout time. Validate it
		// again because the browser-facing callback must never become an open
		// redirect.
		redirectURI := biz.DecodeSAMLRelayState(r.FormValue("RelayState"))
		if !origins.AllowsRedirect(redirectURI, browserOrigin(r)) {
			redirectURI = origins.DefaultFrontendURL("/login", r)
		}
		http.Redirect(w, r, redirectURI, http.StatusFound)
	}
}

func ssoProviderID(path, prefix string) (int64, bool) {
	raw := strings.TrimPrefix(path, prefix)
	if raw == path || raw == "" || strings.Contains(raw, "/") {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0
}

func browserOrigin(r *http.Request) string {
	return weborigin.RequestOrigin(r)
}

func appendQuery(rawURL, key, value string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	query := parsed.Query()
	query.Set(key, value)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// originFromURL returns the scheme://host of an absolute URL, or "" if the
// input is empty, unparsable, or relative.
func originFromURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func forbiddenURL(redirectURI, fallbackOrigin, reason string) string {
	origin := fallbackOrigin
	if o := originFromURL(redirectURI); o != "" {
		origin = o
	}
	forbidden := origin + "/403"
	if reason != "" {
		forbidden += "?reason=" + url.QueryEscape(reason)
	}
	return forbidden
}
