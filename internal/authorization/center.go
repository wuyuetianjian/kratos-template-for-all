package authorization

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aifoundation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"go.opentelemetry.io/otel/trace"
)

const (
	manageSourceOperation   = v1.OperationAuthorizationServicePutSourcePolicy
	readSourceOperation     = v1.OperationAuthorizationServiceGetSourcePolicy
	submitIdentityOperation = v1.OperationAuthorizationServiceSubmitIdentity
	readIdentityOperation   = v1.OperationAuthorizationServiceGetIdentity
	reviewIdentityOperation = v1.OperationAuthorizationServiceReviewIdentity
	ToolOperation           = "ai.tool.execute"
)

type Center struct {
	gate                                    *aifoundation.Gate
	repo                                    Repository
	runs                                    RunVerifier
	audit                                   biz.AuditLogRepo
	enabled, simulate                       bool
	maxBatch, maxPolicy                     int
	providerTimeout, permitTTL, identityTTL time.Duration
	providers                               map[string]LiveProvider

	// Cache immutable compiled policy metadata only. The primary epoch
	// is checked on lookup and before any positive decision leaves the center.
	cacheMu sync.RWMutex
	cached  *compiledSource
}

func NewCenter(gate *aifoundation.Gate, repo Repository, runs RunVerifier, audit biz.AuditLogRepo, config *conf.AI) (*Center, error) {
	return NewCenterWithConnectors(gate, repo, runs, audit, config, nil)
}

type ConnectorProviders map[string]LiveProvider

func NewCenterWithConnectors(gate *aifoundation.Gate, repo Repository, runs RunVerifier, audit biz.AuditLogRepo, config *conf.AI, registered ConnectorProviders) (*Center, error) {
	settings := config.GetAuthorization()
	c := &Center{gate: gate, repo: repo, runs: runs, audit: audit, enabled: config.GetEnabled() && settings.GetEnabled()}
	if !c.enabled {
		return c, nil
	}
	c.simulate = settings.GetEnableSimulated()
	c.maxBatch, c.maxPolicy = int(settings.GetMaxBatch()), int(settings.GetMaxPolicyBytes())
	c.providerTimeout, c.permitTTL = settings.GetProviderTimeout().AsDuration(), settings.GetPermitTtl().AsDuration()
	c.identityTTL = settings.GetIdentityTtl().AsDuration()
	if c.maxBatch < 1 || c.maxBatch > 500 {
		return nil, fmt.Errorf("max_batch must be 1–500")
	}
	if c.maxPolicy < 1 || settings.GetMaxProviderResponseBytes() == 0 {
		return nil, fmt.Errorf("max_policy_bytes and max_provider_response_bytes must be positive")
	}
	if c.providerTimeout <= 0 || c.permitTTL <= 0 || c.identityTTL <= 0 {
		return nil, fmt.Errorf("provider_timeout, permit_ttl, and identity_ttl must be positive")
	}
	providers, err := newLiveProviders(settings.GetProviders(), int64(settings.GetMaxProviderResponseBytes()))
	if err != nil {
		return nil, err
	}
	for id, provider := range registered {
		if providers[id] != nil {
			return nil, fmt.Errorf("duplicate authorization provider ID")
		}
		providers[id] = provider
	}
	c.providers = providers
	return c, nil
}

func (c *Center) actor(ctx context.Context) (Actor, error) {
	if err := c.gate.Check(ctx); err != nil {
		return Actor{}, err
	}
	if !c.enabled {
		return Actor{}, unavailable()
	}
	auth, _ := biz.AuthFromContext(ctx)
	if auth.CredentialHash == "" || (!auth.IsServiceAccount && !auth.CredentialExpiresAt.After(time.Now())) {
		return Actor{}, v1.ErrorUnauthenticated("verified session required")
	}
	return c.repo.Actor(ctx, auth)
}

func has(ctx context.Context, actor Actor, op string) bool {
	return biz.HasOperation(biz.WithAuthContext(ctx, &biz.AuthContext{Roles: actor.Roles, Permissions: actor.Permissions}), op)
}

func (c *Center) admin(ctx context.Context, op string) (Actor, error) {
	actor, err := c.actor(ctx)
	if err != nil {
		return Actor{}, err
	}
	if actor.ServiceAccount || !has(ctx, actor, op) {
		return Actor{}, v1.ErrorSourceAccessDenied("authorization management access denied")
	}
	return actor, nil
}

func (c *Center) source(ctx context.Context, sourceID string) (*compiledSource, error) {
	epoch, err := c.repo.Epoch(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	c.cacheMu.RLock()
	cached := c.cached
	c.cacheMu.RUnlock()
	if cached != nil && cached.ID == sourceID && cached.Epoch == epoch {
		return cached, nil
	}
	row, err := c.repo.Source(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if !c.sourceModeValid(row) || !c.policySize(row) {
		return nil, unavailable()
	}
	policy, err := compile(row)
	if err != nil {
		return nil, unavailable()
	}
	c.cacheMu.Lock()
	c.cached = policy
	c.cacheMu.Unlock()
	return policy, nil
}

func (c *Center) invalidate(id string) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.cached != nil && c.cached.ID == id {
		c.cached = nil
	}
}

func (c *Center) Check(ctx context.Context, target Target) (Decision, error) {
	decisions, err := c.Batch(ctx, []Target{target})
	if err != nil {
		return Decision{}, err
	}
	return decisions[0], nil
}

type batchItem struct {
	index  int
	target Target
}

type sourceBatch struct {
	policy  *compiledSource
	binding Binding
	items   []batchItem
}

func (c *Center) Batch(ctx context.Context, targets []Target) (result []Decision, resultErr error) {
	ctx, finish := aiobservability.Start(ctx, "authorization")
	defer func() {
		for _, decision := range result {
			outcome := "denied"
			switch {
			case decision.Allowed:
				outcome = "allowed"
			case decision.Reason == "SOURCE_AUTHORIZATION_UNAVAILABLE":
				outcome = "unavailable"
			case decision.Reason == "AUTHORIZATION_CHANGED" || decision.Reason == "RESOURCE_VERSION":
				outcome = "stale"
			}
			aiobservability.Event(ctx, "authorization_decision", outcome)
		}
		finish(aiobservability.Outcome(resultErr))
	}()
	actor, err := c.actor(ctx)
	if err != nil {
		return nil, err
	}
	if len(targets) < 1 || len(targets) > c.maxBatch {
		return nil, v1.ErrorInvalidPayload("invalid authorization batch size")
	}
	execution, executionErr := c.execution(ctx, actor)
	decisions := make([]Decision, len(targets))
	sources := make(map[string]*sourceBatch)
	for index, target := range targets {
		if !validTarget(target) {
			decisions[index] = deny("INVALID_TARGET")
			continue
		}
		if executionErr != nil {
			decisions[index] = deny("RUN_UNAVAILABLE")
			continue
		}
		batch, found := sources[target.SourceID]
		if !found {
			batch = &sourceBatch{}
			batch.policy, _ = c.source(ctx, target.SourceID)
			if batch.policy != nil && batch.policy.Enabled && batch.policy.Mode != "local" && !actor.ServiceAccount {
				batch.binding, _ = c.repo.Binding(ctx, target.SourceID, actor.ID)
				batch.binding = batch.policy.EffectiveBinding(batch.binding)
			}
			sources[target.SourceID] = batch
		}
		if batch.policy == nil || !batch.policy.Enabled {
			decisions[index] = deny("SOURCE_UNAVAILABLE")
			continue
		}
		decisions[index] = c.evaluate(ctx, actor, execution, batch.policy, batch.binding, target)
		if decisions[index].Allowed && batch.policy.Mode != "local" && target.ResourceID != "" && !actor.ServiceAccount {
			batch.items = append(batch.items, batchItem{index, target})
		}
	}
	var callbacks sync.WaitGroup
	for _, batch := range sources {
		if len(batch.items) > 0 {
			callbacks.Go(func() { c.liveCheck(ctx, batch, decisions) })
		}
	}
	callbacks.Wait()

	// Do not return an allow from an obsolete policy or actor. Both
	// lookups are from the primary and happen after external I/O.
	current, actorErr := c.actor(ctx)
	_, runErr := c.execution(ctx, current)
	fresh := actorErr == nil && runErr == nil && sameActor(actor, current)
	epochs := make(map[string]int32, len(sources))
	for sourceID := range sources {
		epochs[sourceID], _ = c.repo.Epoch(ctx, sourceID)
	}
	for index, target := range targets {
		decision := decisions[index]
		if decision.Allowed && (!fresh || !platformAllowed(ctx, current, target.Action) || epochs[target.SourceID] != decision.Epoch ||
			(!decision.ExpiresAt.IsZero() && !decision.ExpiresAt.After(time.Now()))) {
			decision = deny("AUTHORIZATION_CHANGED")
		}
		if err := c.record(ctx, actor, execution, target, decision); err != nil {
			return nil, unavailable()
		}
		decisions[index] = decision
	}
	// A policy can be revoked during the audit writes. Check the primary
	// once more before exporting any authorization proof.
	checked := make(map[string]int32)
	if !slices.ContainsFunc(decisions, func(decision Decision) bool { return decision.Allowed }) {
		return decisions, nil
	}
	finalActor, finalErr := c.actor(ctx)
	_, finalRunErr := c.execution(ctx, finalActor)
	actorCurrent := finalErr == nil && finalRunErr == nil && sameActor(actor, finalActor)
	for index, target := range targets {
		if !decisions[index].Allowed {
			continue
		}
		if _, exists := checked[target.SourceID]; !exists {
			checked[target.SourceID], _ = c.repo.Epoch(ctx, target.SourceID)
		}
		expiry := decisions[index].ExpiresAt
		if !actorCurrent || !platformAllowed(ctx, finalActor, target.Action) ||
			checked[target.SourceID] != decisions[index].Epoch || (!expiry.IsZero() && !expiry.After(time.Now())) {
			decisions[index] = deny("AUTHORIZATION_CHANGED")
			if err := c.record(ctx, actor, execution, target, decisions[index]); err != nil {
				return nil, unavailable()
			}
		}
	}
	return decisions, nil
}

func (c *Center) evaluate(ctx context.Context, actor Actor, execution runContext, policy *compiledSource, binding Binding, target Target) Decision {
	if !platformAllowed(ctx, actor, target.Action) || (target.Epoch != 0 && target.Epoch != policy.Epoch) {
		return deny("RBAC_OR_EPOCH")
	}
	dataset, exists := policy.datasets[target.DatasetID]
	if !exists || !dataset.Enabled {
		return deny("DATASET_UNAVAILABLE")
	}
	if actor.ServiceAccount {
		if !slices.ContainsFunc(policy.Accounts, func(scope AccountScope) bool {
			return scope.AccountID == strconv.FormatInt(actor.ID, 10) && scope.DatasetID == dataset.ID &&
				slices.Contains(scope.Actions, target.Action)
		}) {
			return deny("ACCOUNT_SCOPE")
		}
	} else {
		if policy.Mode != "local" && !binding.verified() {
			return deny("IDENTITY_UNVERIFIED")
		}
		if execution.RunID != "" || target.Action == actionTool {
			if !has(ctx, actor, string(RunAgent)) || execution.RunID == "" || execution.Tool == "" ||
				!slices.ContainsFunc(policy.Agents, func(scope AgentScope) bool {
					return scope.AgentID == execution.AgentID && scope.Tool == execution.Tool &&
						scope.DatasetID == dataset.ID && slices.Contains(scope.Actions, target.Action)
				}) {
				return deny("AGENT_SCOPE")
			}
		}
	}
	if effect(dataset.Rules, actor, binding, target.Action) != "allow" {
		return deny("DATASET_ACL")
	}
	decision := Decision{Allowed: true, Epoch: policy.Epoch}
	if policy.Mode != "local" && !actor.ServiceAccount {
		decision.ExpiresAt = binding.VerifiedUntil
	}
	if target.ResourceID == "" {
		return decision
	}
	key := resourceKey{target.DatasetID, target.ResourceID}
	resource, ok := policy.resources[key]
	set := policy.sets[key]
	if !ok || set == nil || !policy.resourceActive(resource) ||
		target.ContentVersion != resource.ContentVersion || target.ACLVersion != resource.ACLVersion ||
		target.Epoch != policy.Epoch {
		return deny("RESOURCE_VERSION")
	}
	// Source accounts may operate only inside their explicit write scope.
	// They never receive an external user's read authorization.
	if !actor.ServiceAccount && !resourceAllowed(set.Levels, policy.Inheritance, actor, binding, target.Action) {
		return deny("RESOURCE_ACL")
	}
	decision.PermissionSetID = set.ID
	return decision
}

func (c *Center) DatasetScope(ctx context.Context, sourceID string, ids []string) ([]string, int32, error) {
	if !validSourceFilter(sourceID, ids) {
		return nil, 0, v1.ErrorInvalidPayload("invalid dataset scope")
	}
	actor, err := c.actor(ctx)
	if err != nil {
		return nil, 0, err
	}
	if len(ids) > c.maxBatch {
		return nil, 0, v1.ErrorInvalidPayload("invalid dataset scope size")
	}
	execution, runErr := c.execution(ctx, actor)
	policy, sourceErr := c.source(ctx, sourceID)
	scope := []string{}
	var epoch int32
	if runErr == nil && sourceErr == nil && policy.Enabled && !actor.ServiceAccount {
		var binding Binding
		if policy.Mode != "local" {
			binding, _ = c.repo.Binding(ctx, sourceID, actor.ID)
			binding = policy.EffectiveBinding(binding)
		}
		epoch = policy.Epoch
		for _, dataset := range policy.Datasets {
			if len(ids) != 0 && !slices.Contains(ids, dataset.ID) {
				continue
			}
			if c.evaluate(ctx, actor, execution, policy, binding, Target{
				SourceID: sourceID, DatasetID: dataset.ID, Action: actionRetrieve, Epoch: epoch,
			}).Allowed {
				scope = append(scope, dataset.ID)
			}
		}
		current, actorErr := c.actor(ctx)
		_, executionErr := c.execution(ctx, current)
		if currentEpoch, err := c.repo.Epoch(ctx, sourceID); err != nil || currentEpoch != epoch ||
			actorErr != nil || executionErr != nil || !sameActor(actor, current) ||
			!platformAllowed(ctx, current, actionRetrieve) || (policy.Mode != "local" && !binding.verified()) {
			scope, epoch = nil, 0
		}
	}
	decision := deny("SCOPE_EMPTY")
	if len(scope) != 0 {
		decision = Decision{Allowed: true, Epoch: epoch}
	} else {
		epoch = 0
	}
	if err := c.record(ctx, actor, execution, Target{SourceID: sourceID, Action: "dataset_scope"}, decision); err != nil {
		return nil, 0, unavailable()
	}
	if len(scope) > 0 {
		finalActor, actorErr := c.actor(ctx)
		_, finalRunErr := c.execution(ctx, finalActor)
		currentEpoch, err := c.repo.Epoch(ctx, sourceID)
		if err != nil || currentEpoch != epoch || actorErr != nil || finalRunErr != nil ||
			!sameActor(actor, finalActor) || !platformAllowed(ctx, finalActor, actionRetrieve) {
			if err := c.record(ctx, actor, execution, Target{SourceID: sourceID, Action: "dataset_scope"}, deny("AUTHORIZATION_CHANGED")); err != nil {
				return nil, 0, unavailable()
			}
			return nil, 0, nil
		}
	}
	slices.Sort(scope)
	return scope, epoch, nil
}

func (c *Center) record(ctx context.Context, actor Actor, execution runContext, target Target, decision Decision) error {
	if !sourceID(target.SourceID) {
		target = Target{}
	}
	if !identifier(target.DatasetID) {
		target.DatasetID = ""
	}
	if !identifier(target.ResourceID) {
		target.ResourceID = ""
	}
	if !validAction(target.Action) && target.Action != "dataset_scope" {
		target.Action = ""
	}
	detail, err := json.Marshal(struct {
		Target          Target `json:"target"`
		Allowed         bool   `json:"allowed"`
		Reason          string `json:"reason"`
		Epoch           int32  `json:"epoch"`
		PermissionSetID string `json:"permission_set_id,omitempty"`
		ActorKind       string `json:"actor_kind"`
		AgentID         string `json:"agent_id,omitempty"`
		RunID           string `json:"run_id,omitempty"`
		ModelID         string `json:"model_id,omitempty"`
		TraceID         string `json:"trace_id,omitempty"`
	}{target, decision.Allowed, decision.Reason, decision.Epoch, decision.PermissionSetID,
		actorKind(actor), execution.AgentID, execution.RunID, execution.ModelID, trace.SpanContextFromContext(ctx).TraceID().String()})
	if err != nil {
		return err
	}
	return c.audit.CreateAuditLog(ctx, &biz.AuditLogEntry{
		UserID: actor.ID, Username: actor.Username, Action: "authorization",
		ResourceType: "ai_authorization", ResourceName: target.SourceID, Detail: string(detail),
	})
}

func sameActor(left, right Actor) bool {
	if left.ID != right.ID || left.ServiceAccount != right.ServiceAccount || left.SessionID != right.SessionID ||
		left.Organization != right.Organization || !slices.Equal(left.Ancestors, right.Ancestors) || len(left.Roles) != len(right.Roles) {
		return false
	}
	return !slices.ContainsFunc(left.Roles, func(role biz.Role) bool {
		return !slices.ContainsFunc(right.Roles, func(other biz.Role) bool { return other.ID == role.ID })
	})
}

func actorKind(actor Actor) string {
	if actor.ServiceAccount {
		return "service_account"
	}
	return "user"
}

func validTarget(t Target) bool {
	if !sourceID(t.SourceID) || !identifier(t.DatasetID) || !validAction(t.Action) || t.Epoch < 0 {
		return false
	}
	if t.ResourceID != "" {
		return t.Action != actionView && t.Action != ActionManageKnowledge && identifier(t.ResourceID) && t.ACLVersion > 0 && t.ContentVersion > 0 && t.Epoch > 0
	}
	return t.ACLVersion == 0 && t.ContentVersion == 0 && t.Action != actionRead && t.Action != actionDownload && t.Action != actionTool
}

func validSourceFilter(id string, ids []string) bool {
	return sourceID(id) && !slices.ContainsFunc(ids, func(value string) bool { return !identifier(value) })
}

func deny(reason string) Decision { return Decision{Reason: reason} }
func unavailable() error          { return v1.ErrorAuthorizationUnavailable("authorization unavailable") }

var errRunContext = errors.New("trusted run context unavailable")

func (c *Center) RequestBodyLimit() int64 {
	return int64(max(c.maxPolicy, c.maxBatch*1024)) + 1024
}

func (b Binding) verified() bool {
	return b.Status == StatusVerified && b.VerifiedUntil.After(time.Now())
}

func (c *Center) BatchLimit() int { return c.maxBatch }

// VerifyConnector checks the registered live source before an incremental pull.
func (c *Center) VerifyConnector(ctx context.Context, id, source, dataset, domain, version string) error {
	policy, err := c.source(ctx, source)
	if err != nil || !policy.Enabled || policy.Mode != "live" || policy.ProviderID != id ||
		policy.IdentityDomain != domain || policy.PolicyVersion != version || policy.Ingestion == nil {
		return toolDenied()
	}
	item, ok := policy.datasets[dataset]
	if !ok || !item.Enabled {
		return toolDenied()
	}
	return nil
}
