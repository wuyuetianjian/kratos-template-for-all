package connector

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

const ManageOperation = "ai.connectors.manage"

type Manager struct {
	registry *Registry
	repo     Repository
	gateway  *knowledge.Center
	auth     *authorization.Center
	accounts *biz.UseCase
	log      *slog.Logger
	stop     context.CancelFunc
	done     chan struct{}
}

func NewManager(registry *Registry, repo Repository, gateway *knowledge.Center, auth *authorization.Center, accounts *biz.UseCase, log *slog.Logger) *Manager {
	return &Manager{registry: registry, repo: repo, gateway: gateway, auth: auth, accounts: accounts, log: log}
}

func (m *Manager) Start(ctx context.Context) error {
	if len(m.registry.ordered) == 0 {
		return nil
	}
	worker, stop := context.WithCancel(ctx)
	m.stop, m.done = stop, make(chan struct{})
	go func() {
		defer close(m.done)
		var workers sync.WaitGroup
		for _, item := range m.registry.ordered {
			workers.Go(func() { m.loop(worker, item) })
		}
		workers.Wait()
	}()
	return nil
}

func (m *Manager) Stop(ctx context.Context) error {
	if m.stop == nil {
		return nil
	}
	m.stop()
	select {
	case <-m.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) loop(ctx context.Context, item *instance) {
	ticker := time.NewTicker(min(m.registry.limits.poll, time.Second))
	defer ticker.Stop()
	initialized := false
	for ctx.Err() == nil {
		if !initialized {
			call, cancel := context.WithTimeout(ctx, m.registry.limits.request)
			err := m.repo.Ensure(call, item.cfg.GetId(), item.scopeKey, time.Now())
			cancel()
			initialized = err == nil
			if err != nil && m.log != nil {
				m.log.Warn("Connector cursor unavailable", "reason", reason(err))
			}
		}
		if initialized {
			m.poll(ctx, item)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) poll(ctx context.Context, item *instance) {
	lim := m.registry.limits
	call, cancel := context.WithTimeout(ctx, lim.request)
	defer cancel()
	lease, err := m.repo.Claim(call, item.cfg.GetId(), item.scopeKey, time.Now(), lim.lease)
	if err != nil || lease.Token == "" {
		return
	}
	call, end := aiobservability.Start(call, "connector_sync")
	more, err := m.applyPage(call, item, &lease)
	end(aiobservability.Outcome(err))
	now := time.Now()
	next, status := now.Add(lim.poll), ""
	var successful time.Time
	if err != nil {
		status = reason(err)
		if m.log != nil && ctx.Err() == nil {
			m.log.Warn("Connector sync deferred", "reason", status)
		}
	} else {
		successful = now
		if more {
			next = now
		}
	}
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), lim.request)
	defer stop()
	if err := m.repo.Finish(persist, lease, next, status, successful); err != nil && m.log != nil {
		m.log.Warn("Connector lease finalization deferred", "reason", reason(err))
	}
}

func (m *Manager) applyPage(ctx context.Context, item *instance, lease *Lease) (bool, error) {
	cfg := item.cfg
	verify := func() error {
		return m.auth.VerifyConnector(ctx, cfg.GetId(), cfg.GetSourceId(), cfg.GetDatasetId(), cfg.GetIdentityDomain(), cfg.GetPolicyVersion())
	}
	if err := verify(); err != nil {
		return false, err
	}
	request := ChangeRequest{RequestID: uuid.NewString(), Source: cfg.GetSourceId(), Dataset: cfg.GetDatasetId(),
		Cursor: lease.Cursor, Sequence: lease.Sequence, Limit: m.registry.limits.pageSize}
	page, err := item.adapter.ListChanges(ctx, request)
	if err != nil {
		return false, err
	}
	if err := validatePage(request, page); err != nil {
		return false, err
	}
	for _, change := range page.Changes {
		if err := verify(); err != nil {
			return false, err
		}
		if err := m.applyChange(ctx, item, change); err != nil {
			return false, err
		}
		if err := m.repo.Checkpoint(ctx, *lease, change.Cursor, change.Sequence, time.Now()); err != nil {
			return false, err
		}
		lease.Cursor, lease.Sequence = change.Cursor, change.Sequence
	}
	return page.More, nil
}

func validatePage(request ChangeRequest, page ChangePage) error {
	if page.RequestID != request.RequestID || page.Source != request.Source || page.Dataset != request.Dataset ||
		page.Cursor != request.Cursor || len(page.Changes) > request.Limit || (page.More && len(page.Changes) == 0) {
		return invalid("Connector change page does not match the current request")
	}
	seen := map[string]bool{request.Cursor: true}
	sequence := request.Sequence
	for _, change := range page.Changes {
		if change.Sequence <= 0 || change.Sequence != sequence+1 || !boundedText(change.ID, 255) ||
			!boundedText(change.Cursor, 1024) || seen[change.Cursor] {
			return invalid("Connector changes require consecutive sequences and new cursors")
		}
		seen[change.Cursor] = true
		sequence = change.Sequence
		if change.Kind == "identities" || change.Kind == "groups" {
			d := change.Directory
			if d == nil || change.Mutation != nil || d.SystemID != request.Source || d.DatasetID != request.Dataset ||
				d.Version <= 0 || d.Version > change.Sequence {
				return invalid("Connector directory change is outside its registered scope")
			}
			continue
		}
		m := change.Mutation
		if m == nil || change.Directory != nil || m.Source.SystemID != request.Source || m.Source.DatasetID != request.Dataset ||
			(m.EventVersion != 0 && m.EventVersion != change.Sequence) || m.SyncID != "" ||
			(change.Kind != knowledge.Ingest && change.Kind != knowledge.ReplaceACL && change.Kind != knowledge.Revoke &&
				change.Kind != knowledge.Delete && change.Kind != knowledge.Move) {
			return invalid("Connector mutation is outside its registered scope")
		}
		if change.Kind == knowledge.Ingest && m.Permission != nil && !m.Permission.ReuseExisting {
			return invalid("Connector content events cannot publish ACL snapshots")
		}
	}
	return nil
}

func (m *Manager) applyChange(ctx context.Context, item *instance, change Change) error {
	cfg := item.cfg
	token := cfg.GetAclAccountToken()
	var operation string
	switch change.Kind {
	case "identities":
		operation = v1.OperationKnowledgeGatewayServiceSyncIdentities
	case "groups":
		operation = v1.OperationKnowledgeGatewayServiceSyncGroups
	case knowledge.Ingest:
		token, operation = cfg.GetContentAccountToken(), v1.OperationKnowledgeGatewayServiceIngest
	case knowledge.ReplaceACL:
		operation = v1.OperationKnowledgeGatewayServiceReplaceACL
	case knowledge.Revoke:
		operation = v1.OperationKnowledgeGatewayServiceRevoke
	case knowledge.Delete:
		operation = v1.OperationKnowledgeGatewayServiceDeleteResource
	case knowledge.Move:
		operation = v1.OperationKnowledgeGatewayServiceMove
	}
	actor, err := m.accounts.AuthorizeServiceAccount(ctx, token, operation)
	if err != nil || actor == nil || !actor.IsServiceAccount {
		return denied()
	}
	ctx = biz.WithAuthContext(ctx, actor)
	if change.Directory != nil {
		_, err := m.gateway.Directory(ctx, *change.Directory, change.Kind == "groups")
		return err
	}
	normalized, err := item.adapter.PrepareChange(ctx, change)
	if err != nil || normalized.superseded {
		return err
	}
	mutation := *normalized.Mutation
	mutation.Kind = change.Kind
	mutation.EventVersion = change.Sequence
	mutation.Key = knowledge.Digest([]any{cfg.GetId(), change.ID, change.Sequence})
	mutation.RequestID = mutation.Key
	if mutation.Generation == 0 && !mutation.Recreate {
		mutation.Generation = 1
	}
	if mutation.Document != nil {
		if !utf8.ValidString(mutation.Document.Content) {
			return invalid("Connector document is not valid UTF-8")
		}
		class := mutation.Document.Classification
		if class != "" && authorization.ClassificationRank(class) == 0 {
			return invalid("invalid source content classification")
		}
		if authorization.ClassificationRank(class) < authorization.ClassificationRank(cfg.GetClassification()) {
			mutation.Document.Classification = cfg.GetClassification()
		}
		if mutation.Document.ModelPolicyID != "" && mutation.Document.ModelPolicyID != cfg.GetModelPolicyId() {
			return invalid("source content policy differs from the Connector policy")
		}
		mutation.Document.ModelPolicyID = cfg.GetModelPolicyId()
	}
	// The gateway uses the freshly authenticated machine principal and
	// fences the current source epoch before committing.
	if err := m.auth.VerifyConnector(ctx, cfg.GetId(), cfg.GetSourceId(), cfg.GetDatasetId(), cfg.GetIdentityDomain(), cfg.GetPolicyVersion()); err != nil {
		return err
	}
	_, err = m.gateway.Mutate(ctx, mutation)
	return err
}

func reason(err error) string {
	switch {
	case aiv1.IsInvalidPayload(err):
		return "INVALID_PAYLOAD"
	case aiv1.IsSourceAccessDenied(err), aiv1.IsUnauthenticated(err):
		return "SOURCE_ACCESS_DENIED"
	case aiv1.IsVersionConflict(err):
		return "VERSION_CONFLICT"
	case aiv1.IsIdempotencyConflict(err):
		return "IDEMPOTENCY_CONFLICT"
	case aiv1.IsInvalidAcl(err), aiv1.IsInvalidSourcePolicy(err):
		return "INVALID_SOURCE_POLICY"
	default:
		return "CONNECTOR_UNAVAILABLE"
	}
}

func (m *Manager) List(ctx context.Context) ([]InstanceStatus, error) {
	if err := m.auth.RequireUserOperation(ctx, ManageOperation); err != nil {
		return nil, err
	}
	items := make([]InstanceStatus, 0, len(m.registry.ordered))
	for _, item := range m.registry.ordered {
		status, err := m.repo.Status(ctx, item.cfg.GetId(), item.scopeKey)
		if err != nil {
			return nil, err
		}
		items = append(items, InstanceStatus{Status: status, Kind: item.cfg.GetKind(), Source: item.cfg.GetSourceId(),
			Dataset: item.cfg.GetDatasetId(), Capabilities: item.adapter.Capabilities()})
	}
	return items, nil
}

type InstanceStatus struct {
	Status
	Kind, Source, Dataset string
	Capabilities          Capabilities
}

func (m *Manager) Trigger(ctx context.Context, id string) error {
	if err := m.auth.RequireUserOperation(ctx, ManageOperation); err != nil {
		return err
	}
	item := m.registry.items[id]
	if item == nil {
		return aiv1.ErrorResourceNotFound("Connector not found")
	}
	now := time.Now()
	if err := m.repo.Ensure(ctx, id, item.scopeKey, now); err != nil {
		return err
	}
	return m.repo.Wake(ctx, id, item.scopeKey, now)
}

func decodeWebhook(body []byte) (Webhook, error) {
	var event Webhook
	if json.Unmarshal(body, &event) != nil || !boundedText(event.EventID, 255) {
		return Webhook{}, invalid("invalid Connector notification")
	}
	return event, nil
}
