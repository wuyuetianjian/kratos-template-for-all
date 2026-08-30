package biz

import (
	"compress/flate"
	"context"
	cryptorand "crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"
	"github.com/go-kratos/kratos/v3/errors"
	dsig "github.com/russellhaering/goxmldsig"
)

// EncodeSAMLRelayState wraps the redirect target in base64url so the RelayState
// contains only URL-safe characters. This is required for the HTTP-Redirect
// binding signature to verify: crewjam appends RelayState to the signed query
// unencoded, while IdPs (e.g. Keycloak) re-encode it before verifying, so any
// ':' or '/' in a raw URL would break the signature.
func EncodeSAMLRelayState(redirectURI string) string {
	if redirectURI == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(redirectURI))
}

// DecodeSAMLRelayState reverses EncodeSAMLRelayState. A value that is not valid
// base64url is returned unchanged so previously-issued raw RelayStates still work.
func DecodeSAMLRelayState(relayState string) string {
	if relayState == "" {
		return ""
	}
	decoded, err := base64.RawURLEncoding.DecodeString(relayState)
	if err != nil {
		return relayState
	}
	return string(decoded)
}

// GenerateSAMLKeyPair creates a fresh self-signed RSA key pair for signing SAML
// AuthnRequests. It returns the private key and certificate as PEM strings to be
// stored in the provider config (sp_private_key/sp_certificate); the certificate
// must also be registered on the IdP so it can verify the request signature.
func (uc *UseCase) GenerateSAMLKeyPair(commonName string) (privateKeyPEM, certificatePEM string, err error) {
	commonName = strings.TrimSpace(commonName)
	if commonName == "" {
		commonName = "temperate-sp"
	}
	key, err := rsa.GenerateKey(cryptorand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	serial, err := cryptorand.Int(cryptorand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(cryptorand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return string(keyPEM), string(certPEM), nil
}

func (uc *UseCase) SAMLAuthURL(_ context.Context, providerID int64, callbackURL, redirectURI string) (string, error) {
	provider, err := uc.enabledSAMLProvider(context.Background(), providerID)
	if err != nil {
		return "", err
	}
	sp, err := newSAMLServiceProvider(provider, callbackURL)
	if err != nil {
		return "", err
	}
	req, err := sp.MakeAuthenticationRequest(samlConfigValue(provider.Config, "idp_sso_url", "sso_url"), saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return "", errors.BadRequest(reasonInvalidArgument, "saml: build authn request: "+err.Error())
	}
	redirectURL, err := req.Redirect(EncodeSAMLRelayState(redirectURI), sp)
	if err != nil {
		return "", errors.BadRequest(reasonInvalidArgument, "saml: build redirect url: "+err.Error())
	}
	return redirectURL.String(), nil
}

func (uc *UseCase) CompleteSAMLLogin(ctx context.Context, providerID int64, acsURL, samlResponseB64, relayState string) (*LoginResult, string, error) {
	redirectURI := relayState
	if redirectURI == "" {
		redirectURI = "/admin"
	}
	provider, err := uc.enabledSAMLProvider(ctx, providerID)
	if err != nil {
		return nil, redirectURI, err
	}
	sp, err := newSAMLServiceProvider(provider, acsURL)
	if err != nil {
		return nil, redirectURI, err
	}

	formData := url.Values{
		"SAMLResponse": {samlResponseB64},
		"RelayState":   {relayState},
	}
	fakeReq, err := http.NewRequestWithContext(ctx, http.MethodPost, acsURL,
		strings.NewReader(formData.Encode()))
	if err != nil {
		return nil, redirectURI, err
	}
	fakeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// crewjam's ParseResponse reads req.PostForm/req.Form directly and does not
	// call ParseForm itself, so populate them here or SAMLResponse reads empty.
	if err := fakeReq.ParseForm(); err != nil {
		return nil, redirectURI, err
	}

	assertion, err := sp.ParseResponse(fakeReq, []string{})
	if err != nil {
		detail := err.Error()
		// crewjam returns a generic "authentication failed"; the real reason is
		// in PrivateErr — surface it so failures are diagnosable.
		if ire, ok := err.(*saml.InvalidResponseError); ok && ire.PrivateErr != nil {
			detail = ire.PrivateErr.Error()
		}
		return nil, redirectURI, errors.Unauthorized(reasonUnauthorized, "saml: invalid response: "+detail)
	}

	username, displayName, email := samlExtractUser(provider.Config, assertion)
	if username == "" {
		return nil, redirectURI, errors.Unauthorized(reasonUnauthorized, "saml: response contains no username")
	}
	nameID := ""
	if assertion.Subject != nil && assertion.Subject.NameID != nil {
		nameID = strings.TrimSpace(assertion.Subject.NameID.Value)
	}

	user, err := uc.authRepo.UpsertExternalUser(ctx, username, displayName, email, string(SSOTypeSAML2))
	if err != nil {
		return nil, redirectURI, err
	}
	if user.Disabled {
		return nil, redirectURI, errors.Forbidden(reasonUserDisabled, "user is disabled")
	}
	_, roles, err := uc.authRepo.EffectivePermissions(ctx, user.ID)
	if err != nil {
		return nil, redirectURI, err
	}
	token, err := uc.signToken(user)
	if err != nil {
		return nil, redirectURI, err
	}
	user.Roles = roles
	return &LoginResult{Token: token, User: user, SSONameID: nameID, LoginSource: ssoLoginSource(provider)}, redirectURI, nil
}

// SSOLogoutURL builds the IdP logout URL for a session's provider. Returns "" if
// the provider does not support/require a browser logout redirect.
func (uc *UseCase) SSOLogoutURL(ctx context.Context, providerID int64, nameID, backendOrigin, redirectURI string) (string, error) {
	provider, err := uc.ssoRepo.GetSSOProvider(ctx, providerID)
	if err != nil {
		if errors.IsNotFound(err) {
			return "", nil
		}
		return "", err
	}
	switch provider.Type {
	case string(SSOTypeSAML2), string(SSOTypeSAML1):
		sloCallback := backendOrigin + fmt.Sprintf("/v1/sso/slo/%d", providerID)
		sp, err := newSAMLServiceProvider(provider, sloCallback)
		if err != nil {
			return "", err
		}
		if sp.GetSLOBindingLocation(saml.HTTPRedirectBinding) == "" {
			return "", nil
		}
		u, err := samlSignedRedirectLogout(sp, nameID, EncodeSAMLRelayState(redirectURI))
		if err != nil {
			return "", errors.BadRequest(reasonInvalidArgument, "saml: build logout request: "+err.Error())
		}
		return u, nil
	case string(SSOTypeOIDC), string(SSOTypeOAuth2):
		return uc.OIDCLogoutURL(ctx, providerID, redirectURI)
	default:
		return "", nil
	}
}

// samlSignedRedirectLogout builds a HTTP-Redirect binding LogoutRequest URL with
// a query-string signature. crewjam's own LogoutRequest.Redirect does not sign
// the query (only embeds an XML signature), which strict IdPs like Keycloak
// reject with "SigAlg was null". This mirrors crewjam's AuthnRequest.Redirect.
func samlSignedRedirectLogout(sp *saml.ServiceProvider, nameID, relayState string) (string, error) {
	idpURL := sp.GetSLOBindingLocation(saml.HTTPRedirectBinding)
	// Build the request without an embedded XML signature; we query-sign instead.
	sigMethod := sp.SignatureMethod
	sp.SignatureMethod = ""
	req, err := sp.MakeLogoutRequest(idpURL, nameID)
	sp.SignatureMethod = sigMethod
	if err != nil {
		return "", err
	}

	var encoded strings.Builder
	b64w := base64.NewEncoder(base64.StdEncoding, &encoded)
	deflateW, _ := flate.NewWriter(b64w, 9)
	doc := etree.NewDocument()
	doc.SetRoot(req.Element())
	if _, err := doc.WriteTo(deflateW); err != nil {
		return "", err
	}
	if err := deflateW.Close(); err != nil {
		return "", err
	}
	if err := b64w.Close(); err != nil {
		return "", err
	}

	rv, err := url.Parse(idpURL)
	if err != nil {
		return "", err
	}
	query := rv.RawQuery
	if query != "" {
		query += "&"
	}
	query += "SAMLRequest=" + url.QueryEscape(encoded.String())
	if relayState != "" {
		query += "&RelayState=" + relayState
	}
	if sigMethod != "" {
		query += "&SigAlg=" + url.QueryEscape(sigMethod)
		signingCtx, err := saml.GetSigningContext(sp)
		if err != nil {
			return "", err
		}
		sig, err := signingCtx.SignString(query)
		if err != nil {
			return "", err
		}
		query += "&Signature=" + url.QueryEscape(base64.StdEncoding.EncodeToString(sig))
	}
	rv.RawQuery = query
	return rv.String(), nil
}

func (uc *UseCase) enabledSAMLProvider(ctx context.Context, providerID int64) (*SSOProvider, error) {
	provider, err := uc.ssoRepo.GetSSOProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if !provider.Enabled {
		return nil, errors.NotFound(reasonNotFound, "sso provider not found")
	}
	if provider.Type != string(SSOTypeSAML2) && provider.Type != string(SSOTypeSAML1) {
		return nil, errors.BadRequest(reasonInvalidArgument, "sso provider is not saml")
	}
	return provider, nil
}

func newSAMLServiceProvider(p *SSOProvider, acsURL string) (*saml.ServiceProvider, error) {
	idpMeta, err := buildSAMLIDPMetadata(p.Config)
	if err != nil {
		return nil, err
	}
	parsedACS, err := url.Parse(acsURL)
	if err != nil {
		return nil, errors.BadRequest(reasonInvalidArgument, "saml: invalid acs url: "+err.Error())
	}
	saml.MaxIssueDelay = 5 * time.Minute
	sp := &saml.ServiceProvider{
		EntityID:    samlConfigValue(p.Config, "sp_entity_id"),
		AcsURL:      *parsedACS,
		IDPMetadata: idpMeta,
		// The login/callback flow is stateless (no server-side store of the
		// AuthnRequest ID), so we cannot supply possibleRequestIDs to validate
		// the assertion's InResponseTo. Allow responses that don't match a
		// tracked request ID; the response signature + audience + time window
		// still gate acceptance.
		AllowIDPInitiated: true,
		// Requested NameID format. Empty/unspecified lets the IdP use its own
		// client default (e.g. Keycloak's "username"), which is what we want by
		// default — otherwise crewjam falls back to "transient" and the NameID
		// comes back as an opaque random id instead of the username.
		AuthnNameIDFormat: samlNameIDFormat(samlConfigValue(p.Config, "name_id_format")),
	}
	if samlConfigValue(p.Config, "sign_request", "sign_requests") == "true" {
		key, cert, err := parseSPKeyAndCert(p.Config)
		if err != nil {
			return nil, errors.BadRequest(reasonInvalidArgument, "saml: invalid sp key/cert: "+err.Error())
		}
		sp.Key = key
		sp.Certificate = cert
		// crewjam only signs the request when SignatureMethod is set; without
		// this the Key/Certificate above are silently ignored and the IdP
		// (e.g. Keycloak with WantAuthnRequestsSigned=true) rejects the request.
		sp.SignatureMethod = dsig.RSASHA256SignatureMethod
	}
	return sp, nil
}

// samlNameIDFormat maps the provider config value to a crewjam NameIDFormat.
// The default (empty) is Unspecified so the IdP applies its own client NameID
// mapping (Keycloak defaults this to the username).
func samlNameIDFormat(v string) saml.NameIDFormat {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "email", "emailaddress":
		return saml.EmailAddressNameIDFormat
	case "persistent":
		return saml.PersistentNameIDFormat
	case "transient":
		return saml.TransientNameIDFormat
	default:
		return saml.UnspecifiedNameIDFormat
	}
}

func buildSAMLIDPMetadata(config map[string]string) (*saml.EntityDescriptor, error) {
	rawCert := strings.TrimSpace(config["idp_certificate"])
	if rawCert == "" {
		return nil, errors.BadRequest(reasonInvalidArgument, "saml: idp_certificate is required")
	}
	// Accept with or without PEM headers.
	if !strings.Contains(rawCert, "-----BEGIN") {
		rawCert = "-----BEGIN CERTIFICATE-----\n" + rawCert + "\n-----END CERTIFICATE-----"
	}
	block, _ := pem.Decode([]byte(rawCert))
	if block == nil {
		return nil, errors.BadRequest(reasonInvalidArgument, "saml: idp_certificate is not valid PEM")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, errors.BadRequest(reasonInvalidArgument, "saml: idp_certificate parse error: "+err.Error())
	}
	// crewjam/saml expects the raw base64 (no headers).
	b64cert := strings.ReplaceAll(strings.ReplaceAll(rawCert,
		"-----BEGIN CERTIFICATE-----", ""),
		"-----END CERTIFICATE-----", "")
	b64cert = strings.TrimSpace(strings.ReplaceAll(b64cert, "\n", ""))

	ssoURL := samlConfigValue(config, "idp_sso_url", "sso_url")
	if ssoURL == "" {
		return nil, errors.BadRequest(reasonInvalidArgument, "saml: idp_sso_url is required")
	}
	// Keycloak's SLO endpoint is the same /protocol/saml URL as SSO; fall back to
	// it when no explicit SLO URL is configured.
	sloURL := firstNonEmpty(samlConfigValue(config, "idp_slo_url", "slo_url"), ssoURL)

	descriptor := &saml.IDPSSODescriptor{
		SSODescriptor: saml.SSODescriptor{
			RoleDescriptor: saml.RoleDescriptor{
				ProtocolSupportEnumeration: "urn:oasis:names:tc:SAML:2.0:protocol",
				KeyDescriptors: []saml.KeyDescriptor{
					{
						Use: "signing",
						KeyInfo: saml.KeyInfo{
							X509Data: saml.X509Data{
								X509Certificates: []saml.X509Certificate{{Data: b64cert}},
							},
						},
					},
				},
			},
			SingleLogoutServices: []saml.Endpoint{
				{Binding: saml.HTTPRedirectBinding, Location: sloURL},
				{Binding: saml.HTTPPostBinding, Location: sloURL},
			},
		},
		SingleSignOnServices: []saml.Endpoint{
			{Binding: saml.HTTPRedirectBinding, Location: ssoURL},
			{Binding: saml.HTTPPostBinding, Location: ssoURL},
		},
	}
	return &saml.EntityDescriptor{
		EntityID:          samlConfigValue(config, "idp_entity_id"),
		IDPSSODescriptors: []saml.IDPSSODescriptor{*descriptor},
	}, nil
}

func parseSPKeyAndCert(config map[string]string) (*rsa.PrivateKey, *x509.Certificate, error) {
	keyPEM := config["sp_private_key"]
	certPEM := config["sp_certificate"]
	if keyPEM == "" || certPEM == "" {
		return nil, nil, fmt.Errorf("sp_private_key and sp_certificate are required for signed requests")
	}
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, nil, err
	}
	rsaKey, ok := pair.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("sp private key must be RSA")
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, nil, err
	}
	return rsaKey, cert, nil
}

func samlExtractUser(config map[string]string, a *saml.Assertion) (username, displayName, email string) {
	// Start from NameID.
	if a.Subject != nil && a.Subject.NameID != nil {
		username = strings.TrimSpace(a.Subject.NameID.Value)
	}

	attrMap := make(map[string]string)
	for _, stmt := range a.AttributeStatements {
		for _, attr := range stmt.Attributes {
			if len(attr.Values) > 0 {
				attrMap[attr.Name] = attr.Values[0].Value
				if attr.FriendlyName != "" {
					attrMap[attr.FriendlyName] = attr.Values[0].Value
				}
			}
		}
	}
	if key := firstNonEmpty(samlConfigValue(config, "user_attr_username", "attr_username")); key != "" {
		if v := attrMap[key]; v != "" {
			username = strings.TrimSpace(v)
		}
	}
	displayName = firstNonEmpty(attrMap[firstNonEmpty(samlConfigValue(config, "user_attr_name", "attr_display_name"), "displayName")],
		attrMap["firstName"]+" "+attrMap["lastName"],
		username)
	email = firstNonEmpty(attrMap[firstNonEmpty(samlConfigValue(config, "user_attr_email", "attr_email"), "email")],
		attrMap["emailAddress"])
	return strings.TrimSpace(username), strings.TrimSpace(displayName), strings.TrimSpace(email)
}

func samlConfigValue(config map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(config[key]); value != "" {
			return value
		}
	}
	return ""
}
