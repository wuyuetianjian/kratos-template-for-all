package data

import (
	"context"
	"database/sql"
	"math"
	"time"

	entsql "entgo.io/ent/dialect/sql"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aiagent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aiapproval"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aiconversation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/airun"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aitoolexecution"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/user"
)

func (r *conversationRepo) Profile(ctx context.Context, id string) (agent.Profile, error) {
	row, err := r.client.AIAgent.Get(ctx, id)
	if err != nil {
		return agent.Profile{}, conversationError(err)
	}
	return agentProfile(row)
}
func agentProfile(row *ent.AIAgent) (agent.Profile, error) {
	var profile agent.Profile
	if err := decodeState(row.State, &profile); err != nil {
		return agent.Profile{}, err
	}
	profile.ID, profile.Revision, profile.Enabled = row.ID, row.Revision, row.Enabled
	return profile, nil
}
func (r *conversationRepo) Profiles(ctx context.Context, after string, limit int, enabled bool) ([]agent.Profile, error) {
	query := r.client.AIAgent.Query().Order(aiagent.ByID()).Limit(limit)
	if after != "" {
		query.Where(aiagent.IDGT(after))
	}
	if enabled {
		query.Where(aiagent.Enabled(true))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, conversationError(err)
	}
	list := make([]agent.Profile, 0, len(rows))
	for _, row := range rows {
		p, err := agentProfile(row)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, nil
}

func (r *conversationRepo) SaveProfile(ctx context.Context, profile agent.Profile, expected int32, actor *biz.AuthContext) error {
	return r.runtimeTx(ctx, func(client *ent.Client) error {
		state, err := encodeState(profile)
		if err != nil {
			return err
		}
		if expected == 0 {
			err = client.AIAgent.Create().SetID(profile.ID).SetRevision(profile.Revision).SetEnabled(profile.Enabled).SetState(state).Exec(ctx)
		} else {
			var n int
			n, err = client.AIAgent.Update().Where(aiagent.IDEQ(profile.ID), aiagent.RevisionEQ(expected)).
				SetRevision(profile.Revision).SetEnabled(profile.Enabled).SetState(state).Save(ctx)
			if err == nil && n != 1 {
				return agentConflict()
			}
		}
		if err != nil {
			return conversationError(err)
		}
		return conversationError(client.AuditLog.Create().SetUserID(actor.UserID).SetUsername(actor.Username).
			SetAction("save").SetResourceType("ai_agent").SetResourceName(profile.ID).Exec(ctx))
	})
}
func (r *conversationRepo) runtimeTx(ctx context.Context, run func(*ent.Client) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return conversationError(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := run(tx.Client()); err != nil {
		return err
	}
	return conversationError(tx.Commit())
}

func (r *conversationRepo) ensureRunQuota(ctx context.Context, owner int64, now time.Time) error {
	exists, err := r.client.AIRunQuota.Get(ctx, owner)
	if err == nil && exists != nil {
		return nil
	}
	if !ent.IsNotFound(err) {
		return conversationError(err)
	}
	err = r.client.AIRunQuota.Create().SetID(owner).SetDay(now.UTC().Format(time.DateOnly)).SetReservedTokens(0).Exec(ctx)
	if ent.IsConstraintError(err) {
		return nil
	}
	return conversationError(err)
}
func reserveRunQuota(ctx context.Context, client *ent.Client, owner int64, request agent.Reservation) (uint32, error) {
	// Acquire the per-owner row lock before reading quota and active runs.
	if err := client.AIRunQuota.UpdateOneID(owner).AddLock(1).Exec(ctx); err != nil {
		return 0, conversationError(err)
	}
	now := time.Now()
	row, err := client.AIRunQuota.Get(ctx, owner)
	if err != nil {
		return 0, conversationError(err)
	}
	day := now.UTC().Format(time.DateOnly)
	reserved := row.ReservedTokens
	if row.Day != day {
		reserved = 0
	}
	override, err := dailyTokenOverride(ctx, client, owner)
	if err != nil {
		return 0, err
	}
	limit := request.DailyTokenBudget
	if override != 0 {
		limit = override
	}
	budget := min(int64(request.MaxRunTokens), limit-reserved)
	if budget <= 0 {
		return 0, v1.ErrorRateLimitExceeded("daily Agent token budget exceeded")
	}
	count, err := client.AIRun.Query().Where(airun.OwnerID(owner), airun.AgentIDNEQ(""), airun.DeadlineAtGT(now),
		airun.StatusIn(airun.StatusRunning, airun.StatusWaitingApproval)).Count(ctx)
	if err != nil {
		return 0, conversationError(err)
	}
	if count >= request.ConcurrentLimit {
		return 0, v1.ErrorRateLimitExceeded("concurrent Agent run limit reached")
	}
	update := client.AIRunQuota.UpdateOneID(owner).SetDay(day).SetReservedTokens(reserved + budget)
	if row.Lock == math.MaxInt64 {
		update.SetLock(0)
	}
	return uint32(budget), conversationError(update.Exec(ctx))
}

func dailyTokenOverride(ctx context.Context, client *ent.Client, owner int64) (int64, error) {
	account, err := client.User.Query().Where(user.IDEQ(int(owner))).Select(user.FieldDailyAiTokenBudget).Only(ctx)
	if err != nil {
		return 0, conversationError(err)
	}
	return int64(account.DailyAiTokenBudget), nil
}

func (r *conversationRepo) PauseRun(ctx context.Context, owner int64, run agent.Run, approval agent.Approval, checkpoint agent.Checkpoint) error {
	return r.runtimeTx(ctx, func(client *ent.Client) error {
		state, err := encodeState(checkpoint)
		if err != nil {
			return err
		}
		n, err := client.AIRun.Update().Where(airun.IDEQ(run.ID), airun.OwnerID(owner), airun.SessionHashEQ(run.SessionHash),
			airun.StatusEQ(airun.StatusRunning), airun.DeadlineAtGT(time.Now())).
			SetStatus(airun.StatusWaitingApproval).SetApprovalID(approval.ID).SetCheckpoint(state).Save(ctx)
		if err != nil || n != 1 {
			return runtimeTransition(err)
		}
		pending, err := encodeState(approval)
		if err != nil {
			return err
		}
		if err := client.AIApproval.Create().SetID(approval.ID).SetStatus(approval.Status).SetState(pending).Exec(ctx); err != nil {
			return conversationError(err)
		}
		return insertTool(ctx, client, owner, checkpoint.Execution)
	})
}

func (r *conversationRepo) Approval(ctx context.Context, owner int64, run agent.Run) (agent.Approval, error) {
	return loadApproval(ctx, r.client, owner, run.ID, run.ApprovalID)
}

func loadApproval(ctx context.Context, client *ent.Client, owner int64, runID, id string) (agent.Approval, error) {
	row, err := client.AIApproval.Get(ctx, id)
	if err != nil {
		return agent.Approval{}, conversationError(err)
	}
	var approval agent.Approval
	if err := decodeState(row.State, &approval); err != nil {
		return agent.Approval{}, err
	}
	if approval.RunID != runID || approval.OwnerID != owner {
		return agent.Approval{}, v1.ErrorResourceNotFound("approval not found")
	}
	approval.Status = row.Status
	if (row.Status == "pending" || row.Status == "approved") && !approval.ExpiresAt.After(time.Now()) {
		approval.Status = "expired"
	}
	return approval, nil
}

func (r *conversationRepo) ExpireApproval(ctx context.Context, owner int64, run agent.Run) (agent.Run, error) {
	err := r.runtimeTx(ctx, func(client *ent.Client) error {
		if err := holdWaitingRun(ctx, client, owner, run, run.ApprovalID); err != nil {
			return err
		}
		item, err := loadApproval(ctx, client, owner, run.ID, run.ApprovalID)
		if err != nil {
			return err
		}
		if item.Status != "expired" {
			return agentConflict()
		}
		if err := storeApproval(ctx, client, item, "expired", true); err != nil {
			return err
		}
		if err := updateToolsByRun(ctx, client, run.ID, "waiting_approval", "cancelled"); err != nil {
			return err
		}
		if err := updateToolsByRun(ctx, client, run.ID, "approved", "cancelled"); err != nil {
			return err
		}
		return terminateWaiting(ctx, client, owner, run)
	})
	if err != nil && !v1.IsVersionConflict(err) {
		return agent.Run{}, err
	}
	return r.Run(ctx, owner, run.ID)
}

func (r *conversationRepo) UsageStatus(ctx context.Context, owner int64) (agent.UsageStatus, error) {
	now := time.Now()
	out := agent.UsageStatus{Day: now.UTC().Format(time.DateOnly)}
	override, err := dailyTokenOverride(ctx, r.client, owner)
	if err != nil {
		return out, err
	}
	out.DailyLimit = override
	row, err := r.client.AIRunQuota.Get(ctx, owner)
	if err == nil && row.Day == out.Day {
		out.ReservedTokens = row.ReservedTokens
	} else if err != nil && !ent.IsNotFound(err) {
		return agent.UsageStatus{}, conversationError(err)
	}
	out.ActiveRuns, err = r.client.AIRun.Query().Where(airun.OwnerID(owner), airun.AgentIDNEQ(""), airun.DeadlineAtGT(now),
		airun.StatusIn(airun.StatusRunning, airun.StatusWaitingApproval)).Count(ctx)
	if err != nil {
		return out, conversationError(err)
	}
	dayStart := now.UTC().Truncate(24 * time.Hour)
	var totals []struct {
		Input    sql.NullInt64
		Output   sql.NullInt64
		Total    sql.NullInt64
		Reported int64
		Finished int64
	}
	err = r.client.AIRun.Query().Where(airun.OwnerID(owner), airun.StartedAtGTE(dayStart),
		airun.FinishedAtNotNil()).Aggregate(
		ent.As(ent.Sum(airun.FieldInputTokens), "input"),
		ent.As(ent.Sum(airun.FieldOutputTokens), "output"),
		ent.As(ent.Sum(airun.FieldTotalTokens), "total"),
		ent.As(ent.Count(), "finished"),
		ent.As(func(s *entsql.Selector) string { return entsql.Count(s.C(airun.FieldTotalTokens)) }, "reported"),
	).Scan(ctx, &totals)
	if err == nil && len(totals) > 0 {
		row := totals[0]
		out.ReportedInput, out.ReportedOutput, out.ReportedTotal = row.Input.Int64, row.Output.Int64, row.Total.Int64
		out.RunsReportingUsage, out.FinishedRuns = row.Reported, row.Finished
	}
	return out, conversationError(err)
}

func storeApproval(ctx context.Context, client *ent.Client, item agent.Approval, status string, clearIntent bool) error {
	if clearIntent {
		item.Intent = ""
	}
	item.Status = status
	state, err := encodeState(item)
	if err != nil {
		return err
	}
	return conversationError(client.AIApproval.UpdateOneID(item.ID).SetStatus(status).SetState(state).Exec(ctx))
}

func (r *conversationRepo) ReviewRun(ctx context.Context, owner int64, run agent.Run, id, digest string, approve bool) (agent.Approval, error) {
	var approval agent.Approval
	err := r.runtimeTx(ctx, func(client *ent.Client) error {
		if err := holdWaitingRun(ctx, client, owner, run, id); err != nil {
			return err
		}
		item, err := loadApproval(ctx, client, owner, run.ID, id)
		if err != nil {
			return err
		}
		if item.Digest != digest {
			return agentConflict()
		}
		status := "rejected"
		if approve {
			status = "approved"
		}
		if item.Status == "approved" && approve {
			approval = item
			return nil
		}
		if item.Status != "pending" && !(item.Status == "approved" && !approve) {
			return agentConflict()
		}
		n, err := client.AIApproval.Update().Where(aiapproval.IDEQ(id), aiapproval.StatusEQ(item.Status)).SetStatus(status).Save(ctx)
		if err != nil || n != 1 {
			return runtimeTransition(err)
		}
		item.Status = status
		if !approve {
			if err := storeApproval(ctx, client, item, status, true); err != nil {
				return err
			}
			item.Intent = ""
		}
		approval = item
		if approve {
			return updateToolsByRun(ctx, client, run.ID, "waiting_approval", "approved")
		}
		if err := updateToolsByRun(ctx, client, run.ID, "waiting_approval", "rejected"); err != nil {
			return err
		}
		if err := updateToolsByRun(ctx, client, run.ID, "approved", "rejected"); err != nil {
			return err
		}
		return terminateWaiting(ctx, client, owner, run)
	})
	return approval, err
}

func holdWaitingRun(ctx context.Context, client *ent.Client, owner int64, run agent.Run, id string) error {
	// An update locks the row so approval review/resume/cancel serialize.
	n, err := client.AIRun.Update().Where(airun.IDEQ(run.ID), airun.OwnerID(owner), airun.SessionHashEQ(run.SessionHash),
		airun.ApprovalIDEQ(id), airun.StatusEQ(airun.StatusWaitingApproval), airun.DeadlineAtGT(time.Now())).
		AddStateLock(1).Save(ctx)
	if err != nil || n != 1 {
		return runtimeTransition(err)
	}
	return nil
}
func terminateWaiting(ctx context.Context, client *ent.Client, owner int64, run agent.Run) error {
	err := client.AIRun.UpdateOneID(run.ID).SetStatus(airun.StatusCancelled).SetFinishedAt(time.Now()).ClearCheckpoint().SetApprovalID("").Exec(ctx)
	if err != nil {
		return conversationError(err)
	}
	n, err := client.AIConversation.Update().Where(aiconversation.IDEQ(run.ConversationID), aiconversation.OwnerID(owner),
		aiconversation.ActiveRunIDEQ(run.ID)).ClearActiveRunID().Save(ctx)
	if err != nil || n != 1 {
		return runtimeTransition(err)
	}
	return nil
}

func (r *conversationRepo) ResumeRun(ctx context.Context, owner int64, run agent.Run, id string) (agent.Run, agent.Checkpoint, error) {
	var checkpoint agent.Checkpoint
	err := r.runtimeTx(ctx, func(client *ent.Client) error {
		now := time.Now()
		n, err := client.AIRun.Update().Where(airun.IDEQ(run.ID), airun.OwnerID(owner), airun.SessionHashEQ(run.SessionHash),
			airun.ApprovalIDEQ(id), airun.StatusEQ(airun.StatusWaitingApproval), airun.DeadlineAtGT(now)).
			SetStatus(airun.StatusRunning).Save(ctx)
		if err != nil || n != 1 {
			return runtimeTransition(err)
		}
		approval, err := loadApproval(ctx, client, owner, run.ID, id)
		if err != nil {
			return err
		}
		if approval.Status != "approved" {
			return agentConflict()
		}
		n, err = client.AIApproval.Update().Where(aiapproval.IDEQ(id), aiapproval.StatusEQ("approved")).SetStatus("consumed").Save(ctx)
		if err != nil || n != 1 {
			return runtimeTransition(err)
		}
		if err := storeApproval(ctx, client, approval, "consumed", true); err != nil {
			return err
		}
		row, err := runRow(ctx, client, owner, run.ID)
		if err != nil {
			return err
		}
		if err := decodeState(row.Checkpoint, &checkpoint); err != nil {
			return err
		}
		if checkpoint.Call == nil || checkpoint.Execution.Digest != approval.Digest || checkpoint.Execution.Tool != approval.Tool {
			return agentConflict()
		}
		if err := client.AIRun.UpdateOneID(run.ID).ClearCheckpoint().SetApprovalID("").Exec(ctx); err != nil {
			return conversationError(err)
		}
		n, err = client.AIToolExecution.Update().Where(aitoolexecution.IDEQ(checkpoint.Execution.ID), aitoolexecution.RunIDEQ(run.ID),
			aitoolexecution.StatusEQ("approved")).SetStatus("running").Save(ctx)
		if err != nil || n != 1 {
			return runtimeTransition(err)
		}
		run.Status, run.ApprovalID = agent.Running, ""
		return nil
	})
	return run, checkpoint, err
}

func runtimeTransition(err error) error {
	if err != nil {
		return conversationError(err)
	}
	return agentConflict()
}
func agentConflict() error { return v1.ErrorVersionConflict("Agent state changed") }

func insertTool(ctx context.Context, client *ent.Client, owner int64, execution agent.ToolExecution) error {
	state, err := encodeState(execution)
	if err != nil {
		return err
	}
	return conversationError(client.AIToolExecution.Create().SetID(execution.ID).SetRunID(execution.RunID).SetOwnerID(owner).
		SetStatus(execution.Status).SetState(state).SetCreatedAt(execution.CreatedAt).Exec(ctx))
}
func (r *conversationRepo) ToolStarted(ctx context.Context, owner int64, execution agent.ToolExecution) error {
	return r.runtimeTx(ctx, func(client *ent.Client) error {
		run, err := runRow(ctx, client, owner, execution.RunID)
		if err != nil {
			return err
		}
		if run.Status != airun.StatusRunning || !run.DeadlineAt.After(time.Now()) {
			return agentConflict()
		}
		return insertTool(ctx, client, owner, execution)
	})
}
func (r *conversationRepo) ToolFinished(ctx context.Context, owner int64, execution agent.ToolExecution) error {
	state, err := encodeState(execution)
	if err != nil {
		return err
	}
	n, err := r.client.AIToolExecution.Update().Where(aitoolexecution.IDEQ(execution.ID), aitoolexecution.OwnerIDEQ(owner),
		aitoolexecution.RunIDEQ(execution.RunID), aitoolexecution.StatusEQ("running")).SetStatus(execution.Status).SetState(state).Save(ctx)
	if err != nil || n != 1 {
		return runtimeTransition(err)
	}
	return nil
}
func (r *conversationRepo) ToolExecutions(ctx context.Context, owner int64, runID string) ([]agent.ToolExecution, error) {
	rows, err := r.client.AIToolExecution.Query().Where(aitoolexecution.RunIDEQ(runID), aitoolexecution.OwnerIDEQ(owner)).
		Order(aitoolexecution.ByCreatedAt(), aitoolexecution.ByID()).Limit(32).All(ctx)
	if err != nil {
		return nil, conversationError(err)
	}
	var executions []agent.ToolExecution
	for _, row := range rows {
		var execution agent.ToolExecution
		if err := decodeState(row.State, &execution); err != nil {
			return nil, err
		}
		execution.Status = row.Status
		executions = append(executions, execution)
	}
	return executions, nil
}
func updateToolsByRun(ctx context.Context, client *ent.Client, runID, before, after string) error {
	_, err := client.AIToolExecution.Update().Where(aitoolexecution.RunIDEQ(runID), aitoolexecution.StatusEQ(before)).SetStatus(after).Save(ctx)
	return conversationError(err)
}
func closeRuntimeState(ctx context.Context, client *ent.Client, run *ent.AIRun) error {
	if run.ApprovalID != "" {
		item, err := loadApproval(ctx, client, run.OwnerID, run.ID, run.ApprovalID)
		if err != nil && !v1.IsResourceNotFound(err) {
			return err
		}
		if err == nil && (item.Status == "pending" || item.Status == "approved" || item.Status == "expired") {
			if err := storeApproval(ctx, client, item, "cancelled", true); err != nil {
				return err
			}
		}
	}

	_, err := client.AIToolExecution.Update().Where(aitoolexecution.RunIDEQ(run.ID), aitoolexecution.StatusIn("running", "waiting_approval", "approved")).
		SetStatus("cancelled").Save(ctx)
	return conversationError(err)
}
