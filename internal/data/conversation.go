package data

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"math"
	"time"

	"entgo.io/ent/dialect/sql"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aiconversation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aimessage"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/airun"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type conversationRepo struct{ client *ent.Client }

func NewConversationRepo(data *Data) agent.Repository {
	// The unlogged client shares the primary pool without logging SQL parameters.
	return &conversationRepo{client: data.sensitiveEnt}
}

func (r *conversationRepo) CreateConversation(ctx context.Context, owner int64, item agent.Conversation) (agent.Conversation, error) {
	row, err := r.client.AIConversation.Create().SetID(item.ID).SetOwnerID(owner).SetTitle(item.Title).SetAgentID(item.AgentID).Save(ctx)
	if err != nil {
		return agent.Conversation{}, conversationError(err)
	}
	return toConversation(row), nil
}

func (r *conversationRepo) Conversation(ctx context.Context, owner int64, id string) (agent.Conversation, error) {
	row, err := conversationRow(ctx, r.client, owner, id)
	if err != nil {
		return agent.Conversation{}, err
	}
	return toConversation(row), nil
}

func conversationRow(ctx context.Context, client *ent.Client, owner int64, id string) (*ent.AIConversation, error) {
	row, err := client.AIConversation.Query().Where(
		aiconversation.IDEQ(id), aiconversation.OwnerID(owner), aiconversation.Archived(false),
	).Only(ctx)
	return row, conversationError(err)
}

func (r *conversationRepo) Conversations(ctx context.Context, owner int64, after string, limit int) ([]agent.Conversation, error) {
	query := r.client.AIConversation.Query().Where(aiconversation.OwnerID(owner), aiconversation.Archived(false))
	if after != "" {
		anchor, err := conversationRow(ctx, r.client, owner, after)
		if err != nil {
			return nil, err
		}
		query.Where(aiconversation.Or(
			aiconversation.UpdatedAtLT(anchor.UpdatedAt),
			aiconversation.And(aiconversation.UpdatedAtEQ(anchor.UpdatedAt), aiconversation.IDLT(anchor.ID)),
		))
	}
	rows, err := query.Order(aiconversation.ByUpdatedAt(sql.OrderDesc()), aiconversation.ByID(sql.OrderDesc())).Limit(limit).All(ctx)
	if err != nil {
		return nil, conversationError(err)
	}
	result := make([]agent.Conversation, 0, len(rows))
	for _, row := range rows {
		result = append(result, toConversation(row))
	}
	return result, nil
}

func (r *conversationRepo) ArchiveConversation(ctx context.Context, owner int64, id string) error {
	count, err := r.client.AIConversation.Update().Where(
		aiconversation.IDEQ(id), aiconversation.OwnerID(owner), aiconversation.Archived(false), aiconversation.ActiveRunIDIsNil(),
	).SetArchived(true).Save(ctx)
	if err != nil {
		return conversationError(err)
	}
	if count == 0 {
		return v1.ErrorConversationBusy("conversation changed or has an active run")
	}
	return nil
}

func (r *conversationRepo) Messages(ctx context.Context, owner int64, id string, before int32, limit int, historyOnly bool) ([]agent.Message, error) {
	if _, err := conversationRow(ctx, r.client, owner, id); err != nil {
		return nil, err
	}
	query := r.client.AIMessage.Query().Where(aimessage.ConversationID(id))
	if before > 0 {
		query.Where(aimessage.SequenceLT(before))
	}
	if historyOnly {
		query.Where(aimessage.InContext(true))
	}
	rows, err := query.Order(aimessage.BySequence(sql.OrderDesc())).Limit(limit).All(ctx)
	if err != nil {
		return nil, conversationError(err)
	}
	result := make([]agent.Message, 0, len(rows))
	for _, row := range rows {
		var proofs []agent.Proof
		if len(row.Provenance) > 0 {
			if err := decodeState(row.Provenance, &proofs); err != nil {
				return nil, err
			}
		}
		result = append(result, agent.Message{Proofs: proofs,
			ID: row.ID, RunID: row.RunID, Role: string(row.Role), Content: row.Content,
			Sequence: row.Sequence, CreatedAt: row.CreatedAt,
		})
	}
	return result, nil
}

func (r *conversationRepo) Run(ctx context.Context, owner int64, id string) (agent.Run, error) {
	row, err := runRow(ctx, r.client, owner, id)
	if err != nil {
		return agent.Run{}, err
	}
	return toRun(row), nil
}

func runRow(ctx context.Context, client *ent.Client, owner int64, id string) (*ent.AIRun, error) {
	row, err := client.AIRun.Query().Where(airun.IDEQ(id), airun.OwnerID(owner)).Only(ctx)
	if err != nil {
		return nil, conversationError(err)
	}
	if _, err := conversationRow(ctx, client, owner, row.ConversationID); err != nil {
		return nil, err
	}
	return row, nil
}

func (r *conversationRepo) FindRequest(ctx context.Context, owner int64, conversationID, requestID, digest string) (agent.Run, bool, error) {
	row, err := r.client.AIRun.Query().Where(
		airun.OwnerID(owner), airun.ConversationID(conversationID), airun.ClientRequestID(requestID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return agent.Run{}, false, nil
	}
	if err != nil {
		return agent.Run{}, false, conversationError(err)
	}
	if row.RequestDigest != digest {
		return agent.Run{}, false, v1.ErrorIdempotencyConflict("client request ID already used")
	}
	return toRun(row), true, nil
}

func (r *conversationRepo) Reserve(ctx context.Context, owner int64, request agent.Reservation) (agent.Run, bool, error) {
	result, err := r.reserve(ctx, owner, request)
	if err == nil {
		return result, false, nil
	}
	if v1.IsConversationBusy(err) || v1.IsRateLimitExceeded(err) {
		run, found, lookupErr := r.FindRequest(ctx, owner, request.Run.ConversationID, request.RequestID, request.RequestDigest)
		if found || lookupErr != nil {
			return run, found, lookupErr
		}
		if v1.IsRateLimitExceeded(err) {
			return agent.Run{}, false, err
		}
		return agent.Run{}, false, v1.ErrorConversationBusy("conversation changed or has an active run")
	}
	return agent.Run{}, false, err
}

func (r *conversationRepo) reserve(ctx context.Context, owner int64, request agent.Reservation) (agent.Run, error) {
	if request.Run.AgentID != "" {
		if err := r.ensureRunQuota(ctx, owner, request.Run.StartedAt); err != nil {
			return agent.Run{}, err
		}
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return agent.Run{}, conversationError(err)
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	run := request.Run
	if run.AgentID != "" {
		run.TokenBudget, err = reserveRunQuota(ctx, client, owner, request)
		if err != nil {
			return agent.Run{}, err
		}
	}
	conversation, err := conversationRow(ctx, client, owner, run.ConversationID)
	if err != nil {
		return agent.Run{}, err
	}
	if conversation.Sequence > math.MaxInt32-2 || conversation.ActiveRunID != nil || conversation.AgentID != run.AgentID {
		return agent.Run{}, v1.ErrorConversationBusy("conversation cannot start a run")
	}
	sequence := conversation.Sequence + 1
	count, err := client.AIConversation.Update().Where(
		aiconversation.IDEQ(conversation.ID), aiconversation.OwnerID(owner), aiconversation.Archived(false),
		aiconversation.ActiveRunIDIsNil(), aiconversation.Sequence(conversation.Sequence),
	).SetModelID(run.ModelID).SetActiveRunID(run.ID).SetSequence(sequence).Save(ctx)
	if err != nil {
		return agent.Run{}, conversationError(err)
	}
	if count != 1 {
		return agent.Run{}, v1.ErrorConversationBusy("conversation changed or has an active run")
	}
	row, err := client.AIRun.Create().SetID(run.ID).SetOwnerID(owner).SetConversationID(conversation.ID).
		SetModelID(run.ModelID).SetModelVersion(run.ModelVersion).SetClientRequestID(request.RequestID).
		SetAgentID(run.AgentID).SetAgentRevision(run.AgentRevision).SetSessionHash(run.SessionHash).
		SetTokenBudget(run.TokenBudget).
		SetRequestDigest(request.RequestDigest).SetStartedAt(run.StartedAt).SetDeadlineAt(run.DeadlineAt).Save(ctx)
	if ent.IsConstraintError(err) {
		return agent.Run{}, v1.ErrorConversationBusy("conversation request already exists")
	}
	if err != nil {
		return agent.Run{}, conversationError(err)
	}
	err = client.AIMessage.Create().SetID(request.UserMessageID).SetConversationID(conversation.ID).SetRunID(run.ID).
		SetSequence(sequence).SetRole(aimessage.RoleUser).SetContent(request.Message).Exec(ctx)
	if err != nil {
		return agent.Run{}, conversationError(err)
	}
	if err := tx.Commit(); err != nil {
		return agent.Run{}, conversationError(err)
	}
	return toRun(row), nil
}

func (r *conversationRepo) Finish(ctx context.Context, owner int64, id string, status agent.Status, errorCode string, reply agent.Message, usage *modelcenter.TokenUsage) (agent.Run, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return agent.Run{}, conversationError(err)
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	row, err := runRow(ctx, client, owner, id)
	if err != nil {
		return agent.Run{}, err
	}
	if row.Status != airun.StatusRunning && (row.Status != airun.StatusWaitingApproval || (status != agent.Cancelled && status != agent.TimedOut)) {
		return toRun(row), nil
	}
	now := time.Now()
	if !row.DeadlineAt.After(now) {
		status, errorCode = agent.TimedOut, "RUN_TIMEOUT"
	}
	update := client.AIRun.Update().Where(airun.IDEQ(id), airun.OwnerID(owner), airun.StatusEQ(row.Status)).
		ClearCheckpoint().SetApprovalID("").SetStatus(airun.Status(status)).SetFinishedAt(now).SetErrorCode(errorCode)
	if usage != nil {
		update.SetInputTokens(usage.Input).SetOutputTokens(usage.Output).SetTotalTokens(usage.Total)
	}
	count, err := update.Save(ctx)
	if err != nil {
		return agent.Run{}, conversationError(err)
	}
	if count == 0 {
		_ = tx.Rollback()
		return r.Run(ctx, owner, id)
	}

	conversation, err := conversationRow(ctx, client, owner, row.ConversationID)
	if err != nil {
		return agent.Run{}, err
	}
	conversationUpdate := client.AIConversation.Update().Where(
		aiconversation.IDEQ(conversation.ID), aiconversation.OwnerID(owner), aiconversation.ActiveRunIDEQ(id),
	).ClearActiveRunID()
	if status == agent.Completed {
		conversationUpdate.AddSequence(1)
		count, err := client.AIMessage.Update().Where(
			aimessage.RunID(id), aimessage.ConversationID(conversation.ID), aimessage.RoleEQ(aimessage.RoleUser),
		).SetInContext(true).Save(ctx)
		if err != nil || count != 1 {
			return agent.Run{}, v1.ErrorAuthorizationUnavailable("conversation turn could not be committed")
		}
		var provenance []byte
		if len(reply.Proofs) > 0 {
			provenance, err = encodeState(reply.Proofs)
			if err != nil {
				return agent.Run{}, err
			}
		}
		if err := client.AIMessage.Create().SetID(reply.ID).SetConversationID(conversation.ID).SetRunID(id).
			SetSequence(conversation.Sequence + 1).SetRole(aimessage.RoleAssistant).SetContent(reply.Content).
			SetProvenance(provenance).SetInContext(len(reply.Proofs) == 0).Exec(ctx); err != nil {
			return agent.Run{}, conversationError(err)
		}
	}
	count, err = conversationUpdate.Save(ctx)
	if err != nil || count != 1 {
		return agent.Run{}, v1.ErrorAuthorizationUnavailable("conversation run could not be finalized")
	}
	if row.AgentID != "" {
		if err := closeRuntimeState(ctx, client, row); err != nil {
			return agent.Run{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return agent.Run{}, conversationError(err)
	}
	aiobservability.Event(ctx, "conversation_run", string(status))
	if usage != nil {
		aiobservability.ReportTokens(ctx, usage.Input, usage.Output)
	}
	run := toRun(row)
	run.Status, run.ErrorCode, run.FinishedAt, run.Usage, run.ApprovalID = status, errorCode, now, usage, ""
	return run, nil
}

func toConversation(row *ent.AIConversation) agent.Conversation {
	result := agent.Conversation{ID: row.ID, Title: row.Title, ModelID: row.ModelID, AgentID: row.AgentID, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
	if row.ActiveRunID != nil {
		result.ActiveRunID = *row.ActiveRunID
	}
	return result
}

func toRun(row *ent.AIRun) agent.Run {
	result := agent.Run{
		ID: row.ID, ConversationID: row.ConversationID, ModelID: row.ModelID, ModelVersion: row.ModelVersion,
		AgentID: row.AgentID, AgentRevision: row.AgentRevision, SessionHash: row.SessionHash, ApprovalID: row.ApprovalID,
		TokenBudget: row.TokenBudget,
		Status:      agent.Status(row.Status), ErrorCode: row.ErrorCode, StartedAt: row.StartedAt, DeadlineAt: row.DeadlineAt,
	}
	if row.FinishedAt != nil {
		result.FinishedAt = *row.FinishedAt
	}
	if row.InputTokens != nil && row.OutputTokens != nil && row.TotalTokens != nil {
		result.Usage = &modelcenter.TokenUsage{Input: *row.InputTokens, Output: *row.OutputTokens, Total: *row.TotalTokens}
	}
	return result
}

func conversationError(err error) error {
	if err == nil {
		return nil
	}
	if ent.IsNotFound(err) {
		return v1.ErrorResourceNotFound("conversation or run not found")
	}
	return v1.ErrorAuthorizationUnavailable("conversation storage unavailable")
}
