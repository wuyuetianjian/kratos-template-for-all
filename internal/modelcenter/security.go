package modelcenter

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

type keyring struct {
	active string
	keys   map[string]cipher.AEAD
}

func newKeyring(config *conf.ModelCenter) (keyring, error) {
	ring := keyring{active: config.GetActiveCredentialKeyId(), keys: make(map[string]cipher.AEAD)}
	for id, env := range config.GetCredentialKeyEnv() {
		key, err := base64.StdEncoding.DecodeString(os.Getenv(env))
		if id == "" || len(id) > 64 || strings.Contains(id, ".") || err != nil || len(key) != 32 {
			return keyring{}, fmt.Errorf("invalid model center credential key configuration")
		}
		block, err := aes.NewCipher(key)
		clear(key)
		if err != nil {
			return keyring{}, err
		}
		secret, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return keyring{}, err
		}
		ring.keys[id] = secret
	}
	if ring.active != "" && ring.keys[ring.active] == nil {
		return keyring{}, fmt.Errorf("active model center credential key is missing")
	}
	return ring, nil
}

func (k keyring) seal(id, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	if len(key) > 4096 || strings.ContainsAny(key, "\r\n\x00") {
		return nil, v1.ErrorInvalidPayload("invalid model credential")
	}
	secret := k.keys[k.active]
	if secret == nil {
		return nil, v1.ErrorAuthorizationUnavailable("model credential encryption unavailable")
	}
	return secret.Seal([]byte(k.active+"."), nil, []byte(key), []byte(id)), nil
}

func (k keyring) open(id string, encrypted []byte) (string, error) {
	if len(encrypted) == 0 {
		return "", nil
	}
	keyID, blob, ok := strings.Cut(string(encrypted), ".")
	if ok && k.keys[keyID] != nil {
		plaintext, err := k.keys[keyID].Open(nil, nil, []byte(blob), []byte(id))
		if err == nil {
			key := string(plaintext)
			clear(plaintext)
			return key, nil
		}
	}
	return "", v1.ErrorAuthorizationUnavailable("model credential unavailable")
}

type outboundPolicy struct {
	endpoints   map[string]*endpointRule
	maxTimeout  uint32
	maxResponse int64
}

type endpointRule struct {
	baseURL     string
	host        string
	port        string
	zone        string
	secure      bool
	loopback    netip.Addr
	region      string
	retention   string
	cidrs       []netip.Prefix
	fingerprint string
}

func newOutboundPolicy(config *conf.ModelCenter) (*outboundPolicy, error) {
	policy := &outboundPolicy{
		endpoints:  make(map[string]*endpointRule),
		maxTimeout: config.GetMaxTimeoutSeconds(), maxResponse: int64(config.GetMaxResponseBytes()),
	}
	if len(config.GetEndpoints()) > 0 && (policy.maxTimeout == 0 || policy.maxResponse == 0) {
		return nil, fmt.Errorf("model center requires positive timeout and response limits")
	}
	for _, item := range config.GetEndpoints() {
		u, err := parseEndpoint(item.GetBaseUrl())
		if err != nil {
			return nil, fmt.Errorf("invalid model center endpoint")
		}
		zone := item.GetZone()
		if (zone != "external" && zone != "internal" && zone != "isolated") ||
			strings.TrimSpace(item.GetRegion()) == "" || strings.TrimSpace(item.GetRetentionPolicy()) == "" ||
			(u.Scheme == "http" && (!item.GetAllowInsecureHttp() || zone == "external")) ||
			len(item.GetCidrs()) == 0 {
			return nil, fmt.Errorf("invalid model center endpoint policy")
		}
		host, port := u.Hostname(), u.Port()
		if port == "" {
			port = "443"
			if u.Scheme == "http" {
				port = "80"
			}
		}
		rule := &endpointRule{
			baseURL: u.String(), host: host, port: port, zone: zone, secure: u.Scheme == "https",
			region: strings.TrimSpace(item.GetRegion()), retention: strings.TrimSpace(item.GetRetentionPolicy()),
		}
		cidrs := make([]string, 0, len(item.GetCidrs()))
		for _, value := range item.GetCidrs() {
			prefix, err := netip.ParsePrefix(value)
			if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
				return nil, fmt.Errorf("invalid model center endpoint CIDR")
			}
			prefix = prefix.Masked()
			rule.cidrs = append(rule.cidrs, prefix)
			cidrs = append(cidrs, prefix.String())
		}
		if literal, err := netip.ParseAddr(host); err == nil {
			if literal.IsLoopback() && zone == "isolated" && u.Scheme == "http" && u.Port() != "" &&
				len(rule.cidrs) == 1 && rule.cidrs[0] == netip.PrefixFrom(literal, literal.BitLen()) {
				rule.loopback = literal
			}
			if !rule.allowsIP(literal) {
				return nil, fmt.Errorf("model center endpoint address is outside policy")
			}
		}
		if _, exists := policy.endpoints[rule.baseURL]; exists {
			return nil, fmt.Errorf("duplicate model center endpoint")
		}
		slices.Sort(cidrs)
		hashInput, _ := json.Marshal([]string{rule.baseURL, zone, rule.region, rule.retention, strings.Join(cidrs, ",")})
		digest := sha256.Sum256(hashInput)
		rule.fingerprint = hex.EncodeToString(digest[:])
		policy.endpoints[rule.baseURL] = rule
	}
	return policy, nil
}

func parseEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || u.Opaque != "" ||
		(u.Scheme != "https" && u.Scheme != "http") || len(raw) > 2048 {
		return nil, v1.ErrorInvalidPayload("invalid model endpoint")
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 || strconv.Itoa(number) != port {
			return nil, v1.ErrorInvalidPayload("invalid model endpoint port")
		}
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." || strings.ContainsAny(segment, "\\%") {
			return nil, v1.ErrorInvalidPayload("invalid model endpoint path")
		}
	}
	if strings.ContainsAny(u.Hostname(), "%\\") {
		return nil, v1.ErrorInvalidPayload("invalid model endpoint host")
	}
	return u, nil
}

func (p *outboundPolicy) endpoint(base string) (*endpointRule, error) {
	u, err := parseEndpoint(base)
	if err != nil {
		return nil, err
	}
	rule := p.endpoints[u.String()]
	if rule == nil {
		return nil, v1.ErrorModelAccessDenied("model endpoint is not allowed")
	}
	return rule, nil
}

func (e *endpointRule) allows(class Classification) bool {
	switch class {
	case Public, Internal:
		return true
	case Confidential:
		return e.secure && (e.zone == "internal" || e.zone == "isolated")
	case Restricted:
		return e.secure && e.zone == "isolated"
	default:
		return false
	}
}

var deniedNetworks = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("fd00:ec2::254/128"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

func (e *endpointRule) allowsIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return addr == e.loopback
	}
	return addr.IsGlobalUnicast() && addr.Zone() == "" && (!addr.IsPrivate() || e.zone != "external") &&
		!slices.ContainsFunc(deniedNetworks, func(prefix netip.Prefix) bool { return prefix.Contains(addr) }) &&
		slices.ContainsFunc(e.cidrs, func(prefix netip.Prefix) bool { return prefix.Contains(addr) })
}

func (e *endpointRule) client(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || host != e.host || port != e.port {
				return nil, fmt.Errorf("outbound address differs from endpoint policy")
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, addr := range ips {
				if e.allowsIP(addr) {
					conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.Unmap().String(), port))
					if err == nil {
						return conn, nil
					}
				}
			}
			return nil, fmt.Errorf("no reachable approved endpoint address")
		},
		ForceAttemptHTTP2: true,
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// CredentialBox reuses the deployment key ring for separately namespaced runtime credentials.
type CredentialBox struct{ ring keyring }

func NewCredentialBox(config *conf.ModelCenter) (CredentialBox, error) {
	ring, err := newKeyring(config)
	return CredentialBox{ring: ring}, err
}

func (b CredentialBox) Seal(namespace, value string) ([]byte, error) {
	return b.ring.seal(namespace, value)
}

func (b CredentialBox) Open(namespace string, value []byte) (string, error) {
	return b.ring.open(namespace, value)
}
