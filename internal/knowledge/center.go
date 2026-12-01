package knowledge

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aifoundation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"go.opentelemetry.io/otel/trace"
)

type Center struct {
	worker                                      context.Context
	stopWorker                                  context.CancelFunc
	workerDone                                  chan struct{}
	gate                                        *aifoundation.Gate
	auth                                        *authorization.Center
	repo                                        Repository
	store                                       ObjectStore
	log                                         *slog.Logger
	enabled                                     bool
	inline, bodyLimit, batch, maxSync, attempts int
	poll, lease, timeout, retryDelay            time.Duration
}

func NewCenter(gate *aifoundation.Gate, auth *authorization.Center, repo Repository, config *conf.AI, logger *slog.Logger) (*Center, error) {
	settings := config.GetKnowledge()
	c := &Center{gate: gate, auth: auth, repo: repo, log: logger, enabled: config.GetEnabled() && settings.GetEnabled()}
	if !c.enabled {
		return c, nil
	}
	if !config.GetAuthorization().GetEnabled() || config.GetAuthorization().GetMaxBatch() < 2 {
		return nil, errors.New("knowledge.enabled requires authorization.enabled and authorization.max_batch of at least 2")
	}
	c.inline, c.bodyLimit, c.batch, c.maxSync, c.attempts = int(settings.GetMaxInlineBytes()), int(settings.GetMaxRequestBytes()), int(settings.GetMaxBatch()), int(settings.GetMaxSyncItems()), int(settings.GetMaxAttempts())
	c.poll, c.lease, c.timeout, c.retryDelay = settings.GetPollInterval().AsDuration(), settings.GetLease().AsDuration(), settings.GetOperationTimeout().AsDuration(), settings.GetRetryDelay().AsDuration()
	if c.inline < 1 || c.bodyLimit < c.inline || c.bodyLimit > 64<<20 {
		return nil, errors.New("max_inline_bytes and max_request_bytes must be positive, with max_inline_bytes <= max_request_bytes <= 67108864")
	}
	if c.batch < 1 || c.batch > 500 || c.maxSync < 1 || c.maxSync > 100000 || c.attempts < 1 || c.attempts > 100 {
		return nil, errors.New("max_batch must be 1–500, max_sync_items 1–100000, and max_attempts 1–100")
	}
	if c.poll <= 0 || c.timeout <= 0 || c.lease <= c.timeout || c.retryDelay <= 0 || c.retryDelay > time.Duration(1<<63-1)/256 {
		return nil, errors.New("poll_interval, operation_timeout, and retry_delay must be positive, and lease must exceed operation_timeout")
	}
	store, err := newMinIO(settings)
	if err != nil {
		return nil, err
	}
	c.store = store
	return c, nil
}

func (c *Center) BodyLimit() int64 { return int64(max(c.bodyLimit, 1024)) }
func (c *Center) ValidateBatch(ctx context.Context, count int) error {
	if err := c.checkEnabled(ctx); err != nil {
		return err
	}
	if count < 1 || count > c.batch {
		return invalid()
	}
	return nil
}

func (c *Center) Mutate(ctx context.Context, m Mutation) (Task, error) {
	if err := c.checkEnabled(ctx); err != nil {
		return Task{}, err
	}
	if !validRef(m.Source) || !identifier(m.RequestID, 128) || !identifier(m.Key, 128) || m.EventVersion < 1 || m.Generation < 1 ||
		(m.SyncID != "" && !identifier(m.SyncID, 36)) {
		return Task{}, invalid()
	}
	if traceID := trace.SpanContextFromContext(ctx).TraceID(); traceID.IsValid() {
		m.TraceID = traceID.String()
	}
	if m.Kind == Ingest {
		if m.Document == nil || m.Document.ContentVersion < 1 || len(m.Document.Content) == 0 || len(m.Document.Content) > c.inline ||
			!utf8.ValidString(m.Document.Content) || strings.ContainsRune(m.Document.Content, 0) ||
			(m.Document.ContentType != "text/plain" && m.Document.ContentType != "text/markdown") ||
			authorization.ClassificationRank(m.Document.Classification) == 0 || len(m.Document.Title) > 255 || len(m.Document.Language) > 32 ||
			len(m.Document.ModelPolicyID) > 128 || len(m.Document.Tags) > 64 || slices.ContainsFunc(m.Document.Tags, func(tag string) bool { return !identifier(tag, 64) }) {
			return Task{}, invalid()
		}
		if m.Document.ContentHash != "sha256:"+DigestBody([]byte(m.Document.Content)) {
			return Task{}, v1.ErrorInvalidPayload("document digest mismatch")
		}
	} else if m.Document != nil {
		return Task{}, invalid()
	}
	if m.Kind != Move && m.NewParentID != nil {
		return Task{}, invalid()
	}
	if m.Kind == Move && (m.NewParentID == nil || (*m.NewParentID != "" && !identifier(*m.NewParentID, 255))) {
		return Task{}, invalid()
	}
	if m.ReferenceVersion < 0 || (m.ReferenceVersion > 0 &&
		(m.Source.ResourceType != "directory" || (m.Kind != ReplaceACL && m.Kind != Move))) {
		return Task{}, invalid()
	}
	if m.SyncID != "" && m.Kind != Ingest {
		return Task{}, invalid()
	}
	actions := Actions(m)
	if len(actions) == 0 {
		return Task{}, invalid()
	}
	access, err := c.authorize(ctx, m.Source.SystemID, m.Source.DatasetID, actions)
	if err != nil {
		return Task{}, err
	}
	return c.repo.Mutate(ctx, access, m, c.auth.ValidateIngestionSource, c.maxSync)
}

func Actions(m Mutation) []string {
	switch m.Kind {
	case Ingest:
		result := []string{authorization.ActionIngest}
		if m.Permission != nil && !m.Permission.ReuseExisting {
			result = append(result, authorization.ActionPublish)
		}
		return result
	case ReplaceACL:
		return []string{authorization.ActionPublish}
	case Move:
		return []string{authorization.ActionMove, authorization.ActionPublish}
	case Revoke:
		return []string{authorization.ActionRevoke}
	case Delete:
		return []string{authorization.ActionDelete}
	}
	return nil
}

func (c *Center) Task(ctx context.Context, id string, retry bool) (Task, error) {
	if err := c.checkEnabled(ctx); err != nil {
		return Task{}, err
	}
	if !identifier(id, 64) {
		return Task{}, notFound()
	}
	task, err := c.repo.Task(ctx, id)
	if err != nil {
		return Task{}, err
	}
	actions := []string{authorization.ActionTaskRead}
	if retry {
		actions = append(actions, task.Actions...)
	}
	access, err := c.authorize(ctx, task.Ref.SystemID, task.Ref.DatasetID, actions)
	if err != nil {
		return Task{}, notFound()
	}
	if retry {
		return c.repo.Retry(ctx, access, task)
	}
	return task, nil
}

func (c *Center) Directory(ctx context.Context, req DirectoryRequest, groups bool) (int32, error) {
	if err := c.checkEnabled(ctx); err != nil {
		return 0, err
	}
	if req.Version < 1 || max(len(req.Groups), len(req.Identities)) > c.maxSync || (groups && len(req.Identities) != 0) || (!groups && len(req.Groups) != 0) {
		return 0, invalid()
	}
	action := authorization.ActionIdentitySync
	if groups {
		action = authorization.ActionGroupSync
	}
	access, err := c.authorize(ctx, req.SystemID, req.DatasetID, []string{action})
	if err != nil {
		return 0, err
	}
	return c.repo.Directory(ctx, access, req, groups, c.auth.ValidateIngestionSource)
}

func (c *Center) Sync(ctx context.Context, op string, req SyncRequest) (SyncState, error) {
	if err := c.checkEnabled(ctx); err != nil {
		return SyncState{}, err
	}
	if op != "start" {
		if !identifier(req.ID, 36) {
			return SyncState{}, notFound()
		}
		sync, err := c.repo.Sync(ctx, req.ID)
		if err != nil {
			return SyncState{}, err
		}
		if (req.SystemID != "" && req.SystemID != sync.SystemID) || (req.DatasetID != "" && req.DatasetID != sync.DatasetID) {
			return SyncState{}, notFound()
		}
		req.SystemID, req.DatasetID = sync.SystemID, sync.DatasetID
	}
	actions := []string{authorization.ActionSync}
	if op == "complete" {
		state, err := c.repo.Sync(ctx, req.ID)
		if err != nil {
			return SyncState{}, err
		}
		if state.Mode == "full" {
			actions = append(actions, authorization.ActionDelete)
		}
	}
	access, err := c.authorize(ctx, req.SystemID, req.DatasetID, actions)
	if err != nil {
		return SyncState{}, err
	}
	if (op == "start" && (req.Watermark < 1 || req.Expected < 0 || int(req.Expected) > c.maxSync || (req.Mode != "full" && req.Mode != "incremental"))) ||
		(op == "checkpoint" && (req.Page < 1 || len(req.TaskIDs) > c.maxSync || len(req.Cursor) > 255 || (!req.FinalPage && (req.Cursor == "" || len(req.TaskIDs) == 0)))) {
		return SyncState{}, invalid()
	}
	return c.repo.Sweep(ctx, access, op, req, c.auth.ValidateIngestionSource, c.maxSync)
}

func (c *Center) checkEnabled(ctx context.Context) error {
	if err := c.gate.Check(ctx); err != nil {
		return err
	}
	if !c.enabled {
		return unavailable()
	}
	return nil
}

func (c *Center) authorize(ctx context.Context, source, dataset string, actions []string) (Access, error) {
	subject, err := aifoundation.PrincipalFromContext(ctx)
	if err != nil {
		return Access{}, err
	}
	auth, _ := biz.AuthFromContext(ctx)
	if subject.Kind() != aifoundation.SubjectServiceAccount || auth.CredentialHash == "" || !identifier(source, 128) || !identifier(dataset, 255) {
		return Access{}, denied()
	}
	targets := make([]authorization.Target, 0, len(actions))
	for _, action := range actions {
		targets = append(targets, authorization.Target{SourceID: source, DatasetID: dataset, Action: action})
	}
	decisions, err := c.auth.Batch(ctx, targets)
	if err != nil {
		return Access{}, err
	}
	if len(decisions) != len(actions) || len(decisions) == 0 || slices.ContainsFunc(decisions, func(d authorization.Decision) bool { return !d.Allowed || d.Epoch != decisions[0].Epoch }) {
		return Access{}, denied()
	}
	return Access{AccountID: subject.ID(), Hash: auth.CredentialHash, Epoch: decisions[0].Epoch}, nil
}

func validRef(r Ref) bool {
	if !identifier(r.SystemID, 128) || !identifier(r.DatasetID, 255) || !identifier(r.ResourceID, 255) ||
		(r.ParentID != "" && !identifier(r.ParentID, 255)) || len(r.ResourceURL) > 2048 {
		return false
	}
	if r.ResourceURL != "" {
		u, err := url.Parse(r.ResourceURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
	}
	return r.ResourceType == "directory" || r.ResourceType == "page" || r.ResourceType == "file" || r.ResourceType == "attachment"
}

func identifier(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
}
func unavailable() error { return v1.ErrorAuthorizationUnavailable("knowledge gateway unavailable") }
func invalid() error     { return v1.ErrorInvalidPayload("invalid knowledge request") }
func denied() error      { return v1.ErrorSourceAccessDenied("knowledge source access denied") }
func notFound() error    { return v1.ErrorResourceNotFound("knowledge resource not found") }
func Reason(err error) string {
	if err == nil {
		return ""
	}
	if typed := kratoserrors.FromError(err); typed != nil && typed.Reason != "" {
		return typed.Reason
	}
	return "KNOWLEDGE_UNAVAILABLE"
}
