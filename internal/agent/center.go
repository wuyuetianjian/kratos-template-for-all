package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aifoundation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type Conversation struct {
	ID, Title, ModelID, ActiveRunID, AgentID string
	CreatedAt, UpdatedAt                     time.Time
}

type Message struct {
	Proofs                   []Proof
	ID, RunID, Role, Content string
	Sequence                 int32
	CreatedAt                time.Time
}

type Status string

const (
	Running         Status = "running"
	WaitingApproval Status = "waiting_approval"
	Completed       Status = "completed"
	Cancelled       Status = "cancelled"
	TimedOut        Status = "timed_out"
	Failed          Status = "failed"
)

type Run struct {
	AgentID, SessionHash, ApprovalID  string
	AgentRevision                     int32
	ID, ConversationID, ModelID       string
	ModelVersion                      int32
	TokenBudget                       uint32
	Status                            Status
	ErrorCode                         string
	StartedAt, DeadlineAt, FinishedAt time.Time
	Usage                             *modelcenter.TokenUsage
}

type ChatInput struct {
	ConversationID, ModelID, Message, RequestID, PageContext string
}

type Reservation struct {
	ConcurrentLimit, MaxRunTokens                    int
	DailyTokenBudget                                 int64
	Run                                              Run
	RequestID, RequestDigest, Message, UserMessageID string
}

type Prepared struct {
	run         Run
	owner       int64
	reused      bool
	message     string
	checkpoint  *Checkpoint
	pageContext string
}

type Repository interface {
	CreateConversation(context.Context, int64, Conversation) (Conversation, error)
	Conversation(context.Context, int64, string) (Conversation, error)
	Conversations(context.Context, int64, string, int) ([]Conversation, error)
	ArchiveConversation(context.Context, int64, string) error
	Messages(context.Context, int64, string, int32, int, bool) ([]Message, error)
	Run(context.Context, int64, string) (Run, error)
	FindRequest(context.Context, int64, string, string, string) (Run, bool, error)
	Reserve(context.Context, int64, Reservation) (Run, bool, error)
	Finish(context.Context, int64, string, Status, string, Message, *modelcenter.TokenUsage) (Run, error)
}

type Center struct {
	gate                                           *aifoundation.Gate
	repo                                           Repository
	registry                                       RegistryRepository
	runtime                                        runtimeLimits
	models                                         modelcenter.Gateway
	audit                                          *biz.UseCase
	enabled                                        bool
	messageLimit, responseLimit                    uint32
	turns                                          int
	timeout, storageTimeout, cancelPoll, heartbeat time.Duration
}

func NewCenter(gate *aifoundation.Gate, repo Repository, models modelcenter.Gateway, config *conf.AI, audit *biz.UseCase) (*Center, error) {
	chat := config.GetChat()
	center := &Center{gate: gate, repo: repo, models: models, audit: audit, enabled: config.GetEnabled() && chat.GetEnabled()}
	center.registry, _ = repo.(RegistryRepository)
	var err error
	center.runtime, err = parseRuntime(config)
	if err != nil {
		return nil, err
	}
	if !center.enabled {
		return center, nil
	}
	center.messageLimit = chat.GetMessageMaxBytes()
	center.responseLimit = chat.GetResponseMaxBytes()
	center.turns = int(chat.GetContextTurns())
	center.timeout = chat.GetRunTimeout().AsDuration()
	center.storageTimeout = chat.GetStorageTimeout().AsDuration()
	center.cancelPoll = chat.GetCancelPoll().AsDuration()
	center.heartbeat = chat.GetHeartbeat().AsDuration()
	if center.messageLimit == 0 || center.messageLimit > 65535 || center.responseLimit == 0 || center.responseLimit > 65535 {
		return nil, fmt.Errorf("message_max_bytes and response_max_bytes must be 1–65535")
	}
	if center.turns < 1 || center.turns > 100 {
		return nil, fmt.Errorf("context_turns must be 1–100")
	}
	if center.timeout <= 0 || center.storageTimeout <= 0 || center.cancelPoll <= 0 || center.heartbeat <= 0 {
		return nil, fmt.Errorf("run_timeout, storage_timeout, cancel_poll, and heartbeat must be positive")
	}
	return center, nil
}

func (c *Center) Availability(ctx context.Context) (bool, uint32, error) {
	if _, err := user(ctx); err != nil {
		return false, 0, err
	}
	return c.enabled, c.messageLimit, nil
}

func (c *Center) Heartbeat() time.Duration { return c.heartbeat }

func (c *Center) BodyLimit() int64 {
	// Account for JSON escape sequences plus fixed request metadata.
	return int64(c.messageLimit)*6 + 1024
}

func user(ctx context.Context) (int64, error) {
	principal, err := aifoundation.PrincipalFromContext(ctx)
	if err != nil {
		return 0, err
	}
	if principal.Kind() != aifoundation.SubjectUser {
		return 0, v1.ErrorModelAccessDenied("chat requires a user account")
	}
	return principal.ID(), nil
}

func (c *Center) owner(ctx context.Context) (int64, error) {
	if err := c.gate.Check(ctx); err != nil {
		return 0, err
	}
	if !c.enabled {
		return 0, v1.ErrorChatDisabled("agent chat is disabled")
	}
	return user(ctx)
}

func (c *Center) ChatModels(ctx context.Context) ([]modelcenter.ChatOption, error) {
	if _, err := c.owner(ctx); err != nil {
		return nil, err
	}
	return c.models.ChatModels(ctx)
}

func (c *Center) CreateConversation(ctx context.Context, title string) (Conversation, error) {
	return c.CreateAgentConversation(ctx, title, "")
}
func (c *Center) CreateAgentConversation(ctx context.Context, title, agentID string) (Conversation, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return Conversation{}, err
	}
	title = strings.TrimSpace(title)
	if len(title) > 255 || strings.ContainsRune(title, 0) {
		return Conversation{}, v1.ErrorInvalidPayload("invalid conversation title")
	}
	if agentID != "" {
		profile, err := c.activeProfile(ctx, agentID)
		if err != nil {
			return Conversation{}, err
		}
		if _, err := c.models.ResolveChat(ctx, profile.ModelID); err != nil {
			return Conversation{}, err
		}
	}
	return c.repo.CreateConversation(ctx, owner, Conversation{ID: uuid.NewString(), Title: title, AgentID: agentID})
}

func (c *Center) Conversation(ctx context.Context, id string) (Conversation, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return Conversation{}, err
	}
	if !validID(id) {
		return Conversation{}, notFound()
	}
	return c.currentConversation(ctx, owner, id)
}

func (c *Center) Conversations(ctx context.Context, after string, size uint32) ([]Conversation, string, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return nil, "", err
	}
	if after != "" && !validID(after) {
		return nil, "", v1.ErrorInvalidPayload("invalid conversation cursor")
	}
	limit := listLimit(size)
	items, err := c.repo.Conversations(ctx, owner, after, limit+1)
	if err != nil || len(items) <= limit {
		return items, "", err
	}
	return items[:limit], items[limit-1].ID, nil
}

func (c *Center) Archive(ctx context.Context, id string) error {
	owner, err := c.owner(ctx)
	if err != nil {
		return err
	}
	if !validID(id) {
		return notFound()
	}
	if _, err = c.currentConversation(ctx, owner, id); err != nil {
		return err
	}
	return c.repo.ArchiveConversation(ctx, owner, id)
}

func (c *Center) Messages(ctx context.Context, id string, before int32, size uint32) ([]Message, int32, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !validID(id) || before < 0 {
		return nil, 0, v1.ErrorInvalidPayload("invalid conversation or message cursor")
	}
	limit := listLimit(size)
	items, err := c.repo.Messages(ctx, owner, id, before, limit+1, false)
	if err != nil || len(items) <= limit {
		return items, 0, err
	}
	return items[:limit], items[limit-1].Sequence, nil
}

func (c *Center) Run(ctx context.Context, id string) (Run, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return Run{}, err
	}
	if !validID(id) {
		return Run{}, notFound()
	}
	return c.currentRun(ctx, owner, id)
}

func (c *Center) Cancel(ctx context.Context, id string) (Run, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return Run{}, err
	}
	if !validID(id) {
		return Run{}, notFound()
	}
	run, err := c.repo.Finish(ctx, owner, id, Cancelled, "", Message{}, nil)
	if err == nil {
		c.audit.LogAuditEvent(ctx, "cancel", "ai_run", run.ID, "", string(run.Status))
	}
	return run, err
}

func (c *Center) Begin(ctx context.Context, input ChatInput) (Prepared, error) {
	owner, err := c.owner(ctx)
	if err != nil {
		return Prepared{}, err
	}
	if !validID(input.ConversationID) || !validID(input.RequestID) ||
		(input.ModelID != "" && !validID(input.ModelID)) ||
		strings.TrimSpace(input.Message) == "" || strings.ContainsRune(input.Message, 0) {
		return Prepared{}, v1.ErrorInvalidPayload("invalid chat request")
	}
	if len(input.Message) > int(c.messageLimit) {
		return Prepared{}, v1.ErrorPayloadTooLarge("chat message is too large")
	}
	conversation, err := c.currentConversation(ctx, owner, input.ConversationID)
	if err != nil {
		return Prepared{}, err
	}
	pageContext, err := businessPageContext(input.PageContext)
	if err != nil {
		return Prepared{}, err
	}
	request := input.ModelID + "\x00" + input.Message
	if input.PageContext != "" {
		request += "\x00" + input.PageContext
	}
	digest := sha256.Sum256([]byte(request))
	hash := hex.EncodeToString(digest[:])
	existing, found, err := c.repo.FindRequest(ctx, owner, conversation.ID, input.RequestID, hash)
	if err != nil {
		return Prepared{}, err
	}
	if found {
		return Prepared{run: existing, owner: owner, reused: true}, nil
	}
	if conversation.ActiveRunID != "" {
		return Prepared{}, busy()
	}
	var profile Profile
	var sessionHash string
	if conversation.AgentID != "" {
		profile, err = c.activeProfile(ctx, conversation.AgentID)
		if err != nil {
			return Prepared{}, err
		}
		if input.ModelID != "" && input.ModelID != profile.ModelID {
			return Prepared{}, runtimeDenied()
		}
		auth, _ := biz.AuthFromContext(ctx)
		if auth.CredentialHash == "" || !auth.CredentialExpiresAt.After(time.Now()) {
			return Prepared{}, runtimeDenied()
		}
		input.ModelID, sessionHash = profile.ModelID, auth.CredentialHash
	}
	model, err := c.models.ResolveChat(ctx, input.ModelID)
	if err != nil {
		return Prepared{}, err
	}
	start := time.Now()
	timeout := c.timeout
	if profile.ID == "" {
		timeout = min(timeout, time.Duration(model.Definition.TimeoutSeconds)*time.Second)
	}
	reservation := Reservation{
		Run: Run{
			ID: uuid.NewString(), ConversationID: conversation.ID, ModelID: model.ID, ModelVersion: model.Version,
			AgentID: profile.ID, AgentRevision: profile.Revision, SessionHash: sessionHash,
			Status: Running, StartedAt: start, DeadlineAt: start.Add(timeout),
		},
		RequestID: input.RequestID, RequestDigest: hash, Message: input.Message, UserMessageID: uuid.NewString(),
	}
	if profile.ID != "" {
		reservation.ConcurrentLimit, reservation.MaxRunTokens, reservation.DailyTokenBudget = c.runtime.concurrent, c.runtime.maxRunTokens, c.runtime.dailyTokens
	}
	run, reused, err := c.repo.Reserve(ctx, owner, reservation)
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{run: run, owner: owner, reused: reused, message: input.Message, pageContext: pageContext}, nil
}

func (c *Center) currentConversation(ctx context.Context, owner int64, id string) (Conversation, error) {
	conversation, err := c.repo.Conversation(ctx, owner, id)
	if err != nil || conversation.ActiveRunID == "" {
		return conversation, err
	}
	run, err := c.currentRun(ctx, owner, conversation.ActiveRunID)
	if err != nil {
		// Another transaction may have finished the run and archived or advanced the conversation.
		return Conversation{}, err
	}
	if run.Status != Running && run.Status != WaitingApproval {
		return c.repo.Conversation(ctx, owner, id)
	}
	return conversation, nil
}

func (c *Center) currentRun(ctx context.Context, owner int64, id string) (Run, error) {
	run, err := c.repo.Run(ctx, owner, id)
	if err == nil && (run.Status == Running || run.Status == WaitingApproval) && !run.DeadlineAt.After(time.Now()) {
		return c.repo.Finish(ctx, owner, id, TimedOut, "RUN_TIMEOUT", Message{}, nil)
	}
	if err == nil && run.Status == WaitingApproval && c.registry != nil {
		item, lookup := c.registry.Approval(ctx, owner, run)
		if lookup == nil && item.Status == "expired" {
			return c.registry.ExpireApproval(ctx, owner, run)
		}
	}
	return run, err
}

func validID(id string) bool {
	value, err := uuid.Parse(id)
	return err == nil && value.String() == id
}

func listLimit(size uint32) int {
	if size == 0 {
		return 20
	}
	return int(min(size, 100))
}

func notFound() error { return v1.ErrorResourceNotFound("conversation or run not found") }
func busy() error     { return v1.ErrorConversationBusy("conversation has an active run") }

// VerifyAuthorizationRun loads the trusted execution identity from the active chat run.
func (c *Center) VerifyAuthorizationRun(ctx context.Context, owner int64, id string) (string, string, time.Time, error) {
	if !c.enabled || !validID(id) {
		return "", "", time.Time{}, notFound()
	}
	run, err := c.currentRun(ctx, owner, id)
	if err != nil {
		return "", "", time.Time{}, err
	}
	if run.Status != Running || !run.DeadlineAt.After(time.Now()) {
		return "", "", time.Time{}, notFound()
	}
	if run.AgentID != "" {
		profile, err := c.activeProfile(ctx, run.AgentID)
		auth, _ := biz.AuthFromContext(ctx)
		if err != nil || profile.Revision != run.AgentRevision || auth == nil || run.SessionHash != auth.CredentialHash {
			return "", "", time.Time{}, runtimeDenied()
		}
		return run.AgentID, run.ModelID, run.DeadlineAt, nil
	}
	return basicAgentID, run.ModelID, run.DeadlineAt, nil
}

func (c *Center) activeProfile(ctx context.Context, id string) (Profile, error) {
	if !c.runtime.enabled || c.registry == nil || !validID(id) || !biz.HasOperation(ctx, string(authorization.RunAgent)) {
		return Profile{}, runtimeDenied()
	}
	profile, err := c.registry.Profile(ctx, id)
	if err != nil || !profile.Enabled {
		return Profile{}, runtimeDenied()
	}
	return profile, nil
}
