package authorization

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

type ExternalPrincipal struct {
	Subject string `json:"external_user_id"`
	Domain  string `json:"identity_domain"`
}

type ProviderRequest struct {
	RequestID string            `json:"request_id"`
	SystemID  string            `json:"system_id"`
	Principal ExternalPrincipal `json:"principal"`
	Resources []Target          `json:"resources"`
}

type ProviderDecision struct {
	DatasetID      string `json:"dataset_id"`
	ResourceID     string `json:"resource_id"`
	Action         string `json:"action"`
	ContentVersion int32  `json:"content_version"`
	ACLVersion     int32  `json:"acl_version"`
	Allowed        *bool  `json:"allowed"`
}

type ProviderResponse struct {
	RequestID     string             `json:"request_id"`
	SystemID      string             `json:"system_id"`
	PolicyVersion string             `json:"policy_version"`
	ExpiresAt     time.Time          `json:"expires_at"`
	Decisions     []ProviderDecision `json:"decisions"`
}

type LiveProvider interface {
	BatchCheck(context.Context, ProviderRequest) (ProviderResponse, error)
}

func (c *Center) liveCheck(ctx context.Context, batch *sourceBatch, decisions []Decision) {
	ctx, finish := aiobservability.Start(ctx, "source_authorization")
	outcome := "unavailable"
	defer func() { finish(outcome) }()
	policy := batch.policy
	provider := c.providers[policy.ProviderID]
	if policy.Mode == "simulated" && c.simulate {
		provider = simulatedConnector{source: policy.Source, ttl: c.permitTTL}
	}
	seen := make(map[Target]bool)
	request := ProviderRequest{
		RequestID: uuid.NewString(), SystemID: policy.ID,
		Principal: ExternalPrincipal{Subject: batch.binding.Subject, Domain: policy.IdentityDomain},
	}
	for _, item := range batch.items {
		decisions[item.index] = deny("SOURCE_AUTHORIZATION_UNAVAILABLE")
		if !seen[item.target] {
			request.Resources = append(request.Resources, item.target)
			seen[item.target] = true
		}
	}
	if provider == nil {
		return
	}
	call, cancel := context.WithTimeout(ctx, c.providerTimeout)
	defer cancel()
	reply, err := provider.BatchCheck(call, request)
	if err != nil || call.Err() != nil || reply.RequestID != request.RequestID || reply.SystemID != policy.ID ||
		reply.PolicyVersion != policy.PolicyVersion || !reply.ExpiresAt.After(time.Now()) || len(reply.Decisions) > len(request.Resources) {
		return
	}
	known := make(map[Target]bool)
	for _, result := range reply.Decisions {
		target := Target{
			SourceID: policy.ID, DatasetID: result.DatasetID, ResourceID: result.ResourceID,
			Action: result.Action, ContentVersion: result.ContentVersion, ACLVersion: result.ACLVersion, Epoch: policy.Epoch,
		}
		if _, duplicate := known[target]; duplicate || !seen[target] || result.Allowed == nil {
			return
		}
		known[target] = *result.Allowed
	}
	if len(known) == len(request.Resources) {
		outcome = "ok"
	}
	for _, item := range batch.items {
		allowed, returned := known[item.target]
		if returned && !allowed {
			decisions[item.index] = deny("SOURCE_ACL")
		}
		if returned && allowed {
			key := resourceKey{item.target.DatasetID, item.target.ResourceID}
			decisions[item.index] = Decision{
				Allowed: true, Epoch: policy.Epoch, PermissionSetID: policy.sets[key].ID,
				ExpiresAt: minTime(reply.ExpiresAt, batch.binding.VerifiedUntil),
			}
		}
	}
}

type simulatedConnector struct {
	source Source
	ttl    time.Duration
}

func (s simulatedConnector) BatchCheck(ctx context.Context, request ProviderRequest) (ProviderResponse, error) {
	if ctx.Err() != nil || request.SystemID != s.source.ID || request.Principal.Domain != s.source.IdentityDomain {
		return ProviderResponse{}, unavailable()
	}
	response := ProviderResponse{
		SystemID: request.SystemID, RequestID: request.RequestID, PolicyVersion: s.source.PolicyVersion,
		ExpiresAt: time.Now().Add(s.ttl),
	}
	for _, target := range request.Resources {
		allowed := slices.ContainsFunc(s.source.SimulatedGrants, func(grant SimulatedGrant) bool {
			return grant.Subject == request.Principal.Subject && grant.DatasetID == target.DatasetID &&
				grant.ResourceID == target.ResourceID && grant.Action == target.Action &&
				grant.ContentVersion == target.ContentVersion && grant.ACLVersion == target.ACLVersion
		})
		response.Decisions = append(response.Decisions, ProviderDecision{
			DatasetID: target.DatasetID, ResourceID: target.ResourceID, Action: target.Action,
			ContentVersion: target.ContentVersion, ACLVersion: target.ACLVersion, Allowed: &allowed,
		})
	}
	return response, nil
}

type httpProvider struct {
	url, token    string
	client        *http.Client
	responseLimit int64
}

func newLiveProviders(settings []*conf.AuthorizationCenter_Provider, responseLimit int64) (map[string]LiveProvider, error) {
	result := make(map[string]LiveProvider, len(settings))
	for index, setting := range settings {
		id := setting.GetId()
		endpoint, err := url.Parse(setting.GetUrl())
		token := setting.GetRuntimeToken()
		if token == "" {
			token = os.Getenv(setting.GetTokenEnv())
		}
		if !sourceID(id) || result[id] != nil {
			return nil, fmt.Errorf("providers[%d].id must be valid and unique", index)
		}
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
			endpoint.Fragment != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Opaque != "" {
			return nil, fmt.Errorf("providers[%d].url must be a valid HTTPS callback URL", index)
		}
		if token == "" || strings.ContainsAny(token, "\r\n\x00") {
			return nil, fmt.Errorf("providers[%d] requires a valid access token", index)
		}
		var prefixes []netip.Prefix
		for _, raw := range setting.GetCidrs() {
			prefix, err := netip.ParsePrefix(raw)
			if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
				return nil, fmt.Errorf("providers[%d].cidrs contains an invalid CIDR", index)
			}
			prefixes = append(prefixes, prefix.Masked())
		}
		if len(prefixes) == 0 {
			return nil, fmt.Errorf("providers[%d].cidrs must contain the allowed callback addresses", index)
		}
		if addr, err := netip.ParseAddr(endpoint.Hostname()); err == nil && !providerAllowsIP(prefixes, addr.Unmap()) {
			return nil, fmt.Errorf("providers[%d].url is outside the allowed callback network", index)
		}
		port := endpoint.Port()
		if port == "" {
			port = "443"
		}
		result[id] = &httpProvider{
			url: endpoint.String(), token: token, responseLimit: responseLimit,
			client: providerClient(endpoint.Hostname(), port, prefixes),
		}
	}
	return result, nil
}

func providerAllowsIP(prefixes []netip.Prefix, ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && ip.Zone() == "" &&
		!slices.ContainsFunc(providerDeniedNetworks, func(prefix netip.Prefix) bool { return prefix.Contains(ip) }) &&
		slices.ContainsFunc(prefixes, func(prefix netip.Prefix) bool { return prefix.Contains(ip) })
}

func providerClient(host, port string, prefixes []netip.Prefix) *http.Client {
	dialer := &net.Dialer{}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		requestedHost, requestedPort, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(requestedHost, host) || requestedPort != port {
			return nil, unavailable()
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, unavailable()
		}
		for _, candidate := range addresses {
			ip := candidate.Unmap()
			if !providerAllowsIP(prefixes, ip) {
				continue
			}
			if connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
				return connection, nil
			}
		}
		return nil, unavailable()
	}
	return &http.Client{
		Transport:     &http.Transport{DialContext: dial, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var providerDeniedNetworks = []netip.Prefix{
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd00:ec2::254/128"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func (p *httpProvider) BatchCheck(ctx context.Context, request ProviderRequest) (ProviderResponse, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return ProviderResponse{}, unavailable()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(body))
	if err != nil {
		return ProviderResponse{}, unavailable()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.token)
	response, err := p.client.Do(req)
	if err != nil {
		return ProviderResponse{}, unavailable()
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ProviderResponse{}, unavailable()
	}
	reader := &io.LimitedReader{R: response.Body, N: p.responseLimit + 1}
	decoder := json.NewDecoder(reader)
	var result ProviderResponse
	if decoder.Decode(&result) != nil || decoder.Decode(new(any)) != io.EOF || reader.N <= 0 {
		return ProviderResponse{}, unavailable()
	}
	return result, nil
}

// ProbeProvider tests the configured callback's authenticated HEAD contract.
func ProbeProvider(ctx context.Context, settings *conf.AuthorizationCenter, provider *conf.AuthorizationCenter_Provider) error {
	clients, err := newLiveProviders([]*conf.AuthorizationCenter_Provider{provider}, int64(settings.GetMaxProviderResponseBytes()))
	if err != nil {
		return err
	}
	client := clients[provider.GetId()].(*httpProvider)
	defer client.client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, settings.GetProviderTimeout().AsDuration())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, client.url, nil)
	if err != nil {
		return unavailable()
	}
	req.Header.Set("Authorization", "Bearer "+client.token)
	response, err := client.client.Do(req)
	if err != nil {
		return unavailable()
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return unavailable()
	}
	return nil
}
