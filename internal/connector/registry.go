package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

var connectorID = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
var sourceID = regexp.MustCompile(`^[a-z0-9_-]{1,128}$`)

type Registry struct {
	items   map[string]*instance
	ordered []*instance
	limits  limits
}

type limits struct {
	nativeParallelism                   int
	poll, request, lease, webhookWindow time.Duration
	pageSize                            int
	responseBytes                       int64
}

type instance struct {
	cfg      *conf.ConnectorSettings_Connector
	adapter  Adapter
	scopeKey string
}

func NewRegistry(config *conf.AI) (*Registry, error) {
	registry := &Registry{items: make(map[string]*instance)}
	settings := config.GetConnectors()
	if !config.GetEnabled() || !settings.GetEnabled() {
		return registry, nil
	}
	if !config.GetAuthorization().GetEnabled() || !config.GetKnowledge().GetEnabled() {
		return nil, errors.New("connectors.enabled requires authorization.enabled and knowledge.enabled")
	}
	lim := limits{poll: settings.GetPollInterval().AsDuration(), request: settings.GetRequestTimeout().AsDuration(),
		lease: settings.GetLease().AsDuration(), webhookWindow: settings.GetWebhookWindow().AsDuration(),
		pageSize: int(settings.GetPageSize()), nativeParallelism: int(settings.GetNativeParallelism()), responseBytes: int64(settings.GetResponseMaxBytes())}
	if lim.poll < time.Second || lim.poll > 24*time.Hour || lim.request < time.Second || lim.request > time.Minute ||
		lim.lease <= lim.request || lim.lease > 15*time.Minute || lim.webhookWindow < time.Second || lim.webhookWindow > 15*time.Minute ||
		lim.pageSize < 1 || lim.pageSize > 100 || lim.nativeParallelism < 1 || lim.nativeParallelism > 16 || lim.responseBytes < 1024 || lim.responseBytes > 16<<20 ||
		len(settings.GetInstances()) == 0 || len(settings.GetInstances()) > 32 {
		return nil, errors.New("invalid Connector limits, timeouts or number of instances")
	}
	registry.limits = lim
	ids := make(map[string]bool)
	sources := make(map[string]bool)
	for _, provider := range config.GetAuthorization().GetProviders() {
		ids[provider.GetId()] = true
	}
	for index, cfg := range settings.GetInstances() {
		if !connectorID.MatchString(cfg.GetId()) || ids[cfg.GetId()] || !sourceID.MatchString(cfg.GetSourceId()) || sources[cfg.GetSourceId()] ||
			!boundedText(cfg.GetDatasetId(), 255) || !boundedText(cfg.GetIdentityDomain(), 255) || !boundedText(cfg.GetPolicyVersion(), 255) ||
			(cfg.GetModelPolicyId() != "" && !boundedText(cfg.GetModelPolicyId(), 128)) ||
			authorization.ClassificationRank(cfg.GetClassification()) < 1 {
			return nil, fmt.Errorf("instances[%d]: invalid or duplicate Connector ID, source, dataset, identity or policy", index)
		}
		if !validSecret(cfg.GetFeedToken(), 1) || !validSecret(cfg.GetContentAccountToken(), 1) ||
			!validSecret(cfg.GetAclAccountToken(), 1) || !validSecret(cfg.GetWebhookSecret(), 32) ||
			cfg.GetContentAccountToken() == cfg.GetAclAccountToken() {
			return nil, fmt.Errorf("instances[%d]: feed, webhook and distinct content/ACL credentials are required", index)
		}
		feed, err := newEndpoint(cfg.GetFeedUrl(), cfg.GetFeedCidrs(), lim.request, lim.responseBytes)
		if err != nil {
			return nil, fmt.Errorf("instances[%d].feed_url: %w", index, err)
		}
		base := restConnector{cfg: cfg, feed: feed}
		var adapter Adapter
		switch cfg.GetKind() {
		case "generic_rest":
			if !validSecret(cfg.GetAuthorizationToken(), 1) {
				return nil, errors.New("generic_rest requires an authorization credential")
			}
			base.authorization, err = newEndpoint(cfg.GetAuthorizationUrl(), cfg.GetAuthorizationCidrs(), lim.request,
				int64(config.GetAuthorization().GetMaxProviderResponseBytes()))
			adapter = &base
		case "confluence_cloud":
			adapter, err = newConfluence(base, lim)
		default:
			return nil, errors.New("Connector kind must be generic_rest or confluence_cloud")
		}
		if err != nil {
			return nil, fmt.Errorf("instances[%d]: %w", index, err)
		}
		item := &instance{cfg: cfg, adapter: adapter, scopeKey: knowledge.Digest([]string{
			cfg.GetKind(), cfg.GetSourceId(), cfg.GetDatasetId(), cfg.GetIdentityDomain(), cfg.GetSpaceId(), strings.TrimRight(cfg.GetNativeUrl(), "/"),
		})}
		ids[cfg.GetId()], sources[cfg.GetSourceId()] = true, true
		registry.items[cfg.GetId()] = item
		registry.ordered = append(registry.ordered, item)
	}
	return registry, nil
}

func Providers(registry *Registry) authorization.ConnectorProviders {
	out := make(authorization.ConnectorProviders, len(registry.items))
	for id, item := range registry.items {
		out[id] = item.adapter
	}
	return out
}

func boundedText(value string, size int) bool {
	return value != "" && len(value) <= size && utf8.ValidString(value) && strings.TrimSpace(value) == value &&
		!strings.ContainsFunc(value, unicode.IsControl)
}

func validSecret(value string, minLen int) bool {
	return len(value) >= minLen && boundedText(value, 4096)
}

func hash(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func unavailable() error           { return v1.ErrorAuthorizationUnavailable("Connector unavailable") }
func invalid(message string) error { return v1.ErrorInvalidPayload("%s", message) }
func denied() error                { return v1.ErrorSourceAccessDenied("Connector access denied") }

type restConnector struct {
	cfg                 *conf.ConnectorSettings_Connector
	feed, authorization *endpoint
}

func (c *restConnector) Capabilities() Capabilities {
	return Capabilities{Incremental: true, LiveAuthorization: true}
}

func (c *restConnector) ListChanges(ctx context.Context, request ChangeRequest) (ChangePage, error) {
	var page ChangePage
	err := c.feed.post(ctx, c.cfg.GetFeedToken(), request, &page)
	return page, err
}

func (c *restConnector) PrepareChange(_ context.Context, change Change) (Change, error) {
	return change, nil
}

func (c *restConnector) checkRequest(request authorization.ProviderRequest) bool {
	if request.SystemID != c.cfg.GetSourceId() || request.Principal.Domain != c.cfg.GetIdentityDomain() ||
		!boundedText(request.Principal.Subject, 255) || request.RequestID == "" || len(request.Resources) == 0 {
		return false
	}
	for _, target := range request.Resources {
		if target.SourceID != request.SystemID || target.DatasetID != c.cfg.GetDatasetId() || target.ResourceID == "" {
			return false
		}
	}
	return true
}

func (c *restConnector) BatchCheck(ctx context.Context, request authorization.ProviderRequest) (authorization.ProviderResponse, error) {
	if !c.checkRequest(request) {
		return authorization.ProviderResponse{}, denied()
	}
	var answer authorization.ProviderResponse
	err := c.authorization.post(ctx, c.cfg.GetAuthorizationToken(), request, &answer)
	if err != nil || answer.PolicyVersion != c.cfg.GetPolicyVersion() {
		return authorization.ProviderResponse{}, unavailable()
	}
	return answer, nil
}

func ValidateSyncCredentials(config *conf.AI) error {
	if !config.GetConnectors().GetEnabled() {
		return nil
	}
	for index, cfg := range config.GetConnectors().GetInstances() {
		if biz.ValidateServiceTokenExpiry(cfg.GetContentAccountToken()) != nil || biz.ValidateServiceTokenExpiry(cfg.GetAclAccountToken()) != nil {
			return fmt.Errorf("instances[%d]: content and ACL account tokens must be valid and unexpired", index)
		}
	}
	return nil
}
