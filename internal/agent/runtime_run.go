package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

func (r *Runtime) Stream(ctx context.Context, prepared Prepared, emit func(Event) error) {
	run := prepared.run
	if run.AgentID == "" {
		r.center.Stream(ctx, prepared, emit)
		return
	}
	if prepared.reused {
		_ = emit(Event{Type: "run_snapshot", Run: run})
		return
	}
	auth, _ := biz.AuthFromContext(ctx)
	if auth == nil {
		return
	}
	bounded, stop := context.WithDeadline(ctx, minTimeValue(run.DeadlineAt, auth.CredentialExpiresAt))
	defer stop()
	active, cancel := context.WithCancelCause(bounded)
	defer cancel(nil)
	go r.center.watch(active, cancel, prepared.owner, run.ID)

	messageID := uuid.NewString()
	var status Status
	var code, answer string
	var state Checkpoint
	err := emit(Event{Type: "run_started", Run: run, MessageID: messageID})
	if err == nil {
		var approval Approval
		state, answer, approval, err = r.execute(active, prepared, emit)
		if approval.ID != "" && err == nil {
			run.Status, run.ApprovalID = WaitingApproval, approval.ID
			_ = emit(Event{Type: "approval_required", Run: run, Approval: &approval})
			return
		}
	}
	if err == nil && answer != "" {
		status = Completed
	} else {
		status, code = outcome(context.Cause(active), err, len(answer))
		switch {
		case v1.IsRateLimitExceeded(err):
			code = "RATE_LIMIT_EXCEEDED"
		case v1.IsSourceAccessDenied(err), v1.IsModelAccessDenied(err):
			code = "AUTHORIZATION_CHANGED"
		}
	}
	finish, stopFinish := context.WithTimeout(context.WithoutCancel(ctx), r.center.storageTimeout)
	defer stopFinish()
	final, err := r.center.repo.Finish(finish, prepared.owner, run.ID, status, code, Message{
		ID: messageID, Content: answer, Proofs: state.Proofs,
	}, state.Usage)
	if err != nil {
		_ = emit(Event{Type: "error", Run: run, Code: "RUN_STATE_UNAVAILABLE"})
		return
	}
	r.center.audit.LogAuditEvent(finish, "finish", "ai_run", final.ID, "", string(final.Status))
	switch final.Status {
	case Completed:
		if bounded.Err() == nil && r.auth.RequireUserOperation(bounded, string(authorization.RunAgent)) == nil &&
			r.ReadProofs(bounded, Message{RunID: final.ID, Proofs: state.Proofs}) {
			_ = emit(Event{Type: "text_delta", Run: final, MessageID: messageID, Delta: answer, Proofs: state.Proofs})
		} else {
			_ = emit(Event{Type: "error", Run: final, Code: "AUTHORIZATION_CHANGED"})
		}
	case Cancelled:
		_ = emit(Event{Type: "run_cancelled", Run: final})
	case Failed, TimedOut:
		_ = emit(Event{Type: "error", Run: final, Code: final.ErrorCode})
	}
	if final.Usage != nil {
		_ = emit(Event{Type: "usage", Run: final})
	}
	_ = emit(Event{Type: "run_finished", Run: final})
}

func (r *Runtime) execute(ctx context.Context, p Prepared, emit func(Event) error) (state Checkpoint, answer string, approval Approval, err error) {
	stage := "prepare"
	defer func(logContext context.Context) {
		if recover() != nil {
			answer, approval, err = "", Approval{}, v1.ErrorAuthorizationUnavailable("Agent runtime failed")
		}
		if err != nil && logContext.Err() == nil {
			slog.WarnContext(logContext, "Agent run failed", "run_id", p.run.ID, "stage", stage, "reason", kratoserrors.Reason(err))
		}
	}(ctx)
	run := p.run
	ctx, err = r.auth.BindRun(ctx, run.ID)
	if err != nil {
		return state, "", Approval{}, runtimeDenied()
	}
	profile, err := r.center.activeProfile(ctx, run.AgentID)
	if err != nil || profile.Revision != run.AgentRevision || profile.ModelID != run.ModelID {
		return state, "", Approval{}, runtimeDenied()
	}
	if p.checkpoint == nil {
		state, err = r.initialState(ctx, profile, p)
		if err != nil {
			return state, "", Approval{}, err
		}
	} else {
		state = *p.checkpoint
		if state.Call == nil || !state.ApprovalExpiry.After(time.Now()) || state.Remaining > r.runTokenBudget(run) {
			return state, "", Approval{}, runtimeDenied()
		}
		if state.Remaining <= 0 {
			return state, "", Approval{}, v1.ErrorRateLimitExceeded("Agent run token budget exceeded")
		}
		if err := r.executeTool(ctx, profile, p, &state, *state.Call, true, emit); err != nil {
			return state, "", Approval{}, err
		}
		state.Call, state.Execution = nil, ToolExecution{}
	}
	definitions, err := r.toolDefinitions(ctx, profile)
	if err != nil {
		return state, "", Approval{}, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return state, "", Approval{}, err
		}
		if err := r.recheck(ctx, run, state.Proofs); err != nil {
			return state, "", Approval{}, runtimeDenied()
		}
		tools := definitions
		if slices.ContainsFunc(state.Proofs, func(proof Proof) bool { return proof.Tool == webSearchTool }) {
			tools = nil
		}
		stage = "model"
		output, err := r.ask(ctx, run, &state, tools)
		if err != nil {
			return state, "", Approval{}, err
		}
		if err := ctx.Err(); err != nil {
			return state, "", Approval{}, err
		}
		if len(output.Message.ToolCalls) == 0 {
			stage = "answer"
			answer = output.Message.Content
			if output.Message.Role != "assistant" || strings.TrimSpace(answer) == "" ||
				len(answer) > int(r.center.responseLimit) || strings.ContainsRune(answer, 0) {
				return state, "", Approval{}, invalidRuntime("invalid Agent answer")
			}
			if err := r.recheck(ctx, run, state.Proofs); err != nil {
				return state, "", Approval{}, runtimeDenied()
			}
			return state, answer, Approval{}, nil
		}
		stage = "tool_call"
		if len(output.Message.ToolCalls) != 1 {
			return state, "", Approval{}, invalidRuntime("invalid Agent tool call count")
		}
		call := output.Message.ToolCalls[0]
		if !validText(call.ID, 128) || (call.Type != "" && call.Type != "function") {
			return state, "", Approval{}, invalidRuntime("invalid Agent tool call")
		}
		stage = "search_query"
		call, err = groundWebSearchCall(call, p.message)
		if err != nil {
			return state, "", Approval{}, err
		}
		// Only the tool call enters the execution transcript. Assistant scratch text stays private.
		state.Messages = append(state.Messages, modelcenter.Message{Role: "assistant", ToolCalls: []modelcenter.ToolCall{call}})
		stage = "tool_intent"
		tool, request, err := r.toolIntent(ctx, profile, call)
		if err != nil {
			return state, "", Approval{}, err
		}
		if tool.requiresApproval {
			stage = "approval"
			if len(state.Proofs) != 0 || !webQueryAllowed(tool, request, state) {
				return state, "", Approval{}, runtimeDenied()
			}
			approval, err := r.pause(ctx, p.owner, run, &state, tool, request, call)
			return state, "", approval, err
		}
		stage = "tool_execution"
		if err := r.executeTool(ctx, profile, p, &state, call, false, emit); err != nil {
			return state, "", Approval{}, err
		}
	}
}

func (r *Runtime) runTokenBudget(run Run) int {
	if run.TokenBudget != 0 {
		return int(run.TokenBudget)
	}
	return r.limits.maxRunTokens
}

func (r *Runtime) initialState(ctx context.Context, profile Profile, p Prepared) (Checkpoint, error) {
	state := Checkpoint{Remaining: r.runTokenBudget(p.run)}
	if profile.Prompt != "" {
		state.Messages = append(state.Messages, modelcenter.Message{Role: "system", Content: profile.Prompt})
	}
	if p.pageContext != "" {
		state.Messages = append(state.Messages, modelcenter.Message{Role: "system", Content: p.pageContext})
	}
	history, err := r.center.repo.Messages(ctx, p.owner, p.run.ConversationID, 0, r.center.turns*2, true)
	if err != nil {
		return state, err
	}
	for i := len(history) - 1; i >= 0; i-- {
		message := history[i]
		if len(message.Proofs) == 0 {
			state.Messages = append(state.Messages, modelcenter.Message{Role: message.Role, Content: message.Content})
		}
	}
	state.Messages = append(state.Messages, modelcenter.Message{Role: "user", Content: p.message})
	return state, nil
}

func (r *Runtime) toolDefinitions(ctx context.Context, profile Profile) (json.RawMessage, error) {
	tools, err := r.AvailableTools(ctx, profile.ID)
	if err != nil || len(tools) == 0 {
		return nil, err
	}
	type definition struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	}
	type function struct {
		Type     string     `json:"type"`
		Function definition `json:"function"`
	}
	var definitions []function
	for _, tool := range tools {
		definitions = append(definitions, function{Type: "function", Function: definition{tool.name, tool.description, tool.schema}})
	}
	return json.Marshal(definitions)
}

func (r *Runtime) ask(ctx context.Context, run Run, state *Checkpoint, tools json.RawMessage) (modelcenter.ChatOutput, error) {
	messages, err := json.Marshal(state.Messages)
	if err != nil {
		return modelcenter.ChatOutput{}, err
	}
	// Estimate prompt tokens from serialized input and protocol framing when usage is unavailable.
	promptCost := len(messages) + 64
	available := state.Remaining - promptCost
	if available <= 0 {
		return modelcenter.ChatOutput{}, v1.ErrorRateLimitExceeded("Agent run token budget exceeded")
	}
	outputBudget := available
	if len(tools) != 0 {
		// Reserve the current transcript's prompt cost and a share of the output budget for a follow-up.
		toolOutputBudget := (available - len(tools) - promptCost) / 2
		if toolOutputBudget > 0 {
			outputBudget = toolOutputBudget
		} else {
			tools = nil
		}
	}
	cap := min(outputBudget, int(r.center.responseLimit))
	input := modelcenter.ChatInput{Messages: state.Messages, Tools: tools, MaxTokens: uint32(cap)}
	if len(tools) > 0 {
		input.ToolChoice = json.RawMessage(`"auto"`)
	}
	class := modelcenter.Internal
	for _, proof := range state.Proofs {
		if authorization.ClassificationRank(proof.Classification) > authorization.ClassificationRank(string(class)) {
			class = modelcenter.Classification(proof.Classification)
		}
	}
	pinned := modelcenter.WithExpectedVersion(ctx, run.ModelID, run.ModelVersion)
	pinned = modelcenter.WithOutboundPolicy(pinned, class, func(call context.Context) error { return r.recheck(call, run, state.Proofs) })
	out, err := r.center.models.Chat(pinned, run.ModelID, class, input)
	if err != nil {
		return out, err
	}
	cost := promptCost + len(tools) + cap
	if out.Usage != nil && out.Usage.Total > 0 {
		if out.Usage.Total > int64(state.Remaining) || out.Usage.Output > int64(cap) {
			return out, v1.ErrorRateLimitExceeded("Agent model exceeded the run token budget")
		}
		cost = int(out.Usage.Total)
		if !state.UsageUnknown {
			if state.Usage == nil {
				state.Usage = &modelcenter.TokenUsage{}
			}
			state.Usage.Input += out.Usage.Input
			state.Usage.Output += out.Usage.Output
			state.Usage.Total += out.Usage.Total
		}
	} else {
		state.UsageUnknown, state.Usage = true, nil
	}
	state.Remaining -= cost
	if len(out.Message.ToolCalls) > 0 {
		if len(tools) == 0 {
			return out, invalidRuntime("Agent tool calls are unavailable for this response")
		}
		if state.Remaining <= promptCost {
			return out, v1.ErrorRateLimitExceeded("Agent run token budget exceeded")
		}
	}
	return out, nil
}

func (r *Runtime) toolIntent(ctx context.Context, profile Profile, call modelcenter.ToolCall) (registeredTool, authorization.ToolRequest, error) {
	tool, ok := r.tools[call.Function.Name]
	if !ok || !slices.Contains(profile.Tools, tool.name) {
		return registeredTool{}, authorization.ToolRequest{}, runtimeDenied()
	}
	request, err := r.gateway.CheckIntent(ctx, tool.name, json.RawMessage(call.Function.Arguments))
	if err != nil || !slices.Contains(profile.Datasets, DatasetBinding{request.Target.SourceID, request.Target.DatasetID}) {
		return registeredTool{}, authorization.ToolRequest{}, runtimeDenied()
	}
	return tool, request, nil
}

func (r *Runtime) executeTool(ctx context.Context, profile Profile, p Prepared, state *Checkpoint, call modelcenter.ToolCall, approved bool, emit func(Event) error) error {
	tool, request, err := r.toolIntent(ctx, profile, call)
	if err != nil || tool.requiresApproval != approved || !webQueryAllowed(tool, request, *state) {
		return runtimeDenied()
	}
	if err := r.recheck(ctx, p.run, state.Proofs); err != nil {
		return runtimeDenied()
	}
	if approved {
		readTarget := request.Target
		readTarget.Action = "retrieve"
		if err := r.gateway.Recheck(ctx, tool.name, readTarget); err != nil {
			return runtimeDenied()
		}
	}
	digest := r.approvalDigest(p.run, tool, request)
	record := state.Execution
	if approved {
		if record.Digest != digest || record.Tool != tool.name || !state.ApprovalExpiry.After(time.Now()) || len(state.Proofs) != 0 {
			return runtimeDenied()
		}
		record.Status = "running"
	} else {
		record = ToolExecution{ID: uuid.NewString(), RunID: p.run.ID, Tool: tool.name, Digest: digest, Status: "running", CreatedAt: time.Now()}
		if err := r.center.registry.ToolStarted(ctx, p.owner, record); err != nil {
			return err
		}
	}
	if err := emit(Event{Type: "tool_started", Run: p.run, Tool: &record}); err != nil {
		return err
	}
	until := time.Now().Add(r.limits.toolTimeout)
	if approved {
		until = minTimeValue(until, state.ApprovalExpiry)
	}
	bounded, cancel := context.WithDeadline(context.WithValue(ctx, toolExecutionKey{}, record.ID), until)
	defer cancel()
	bounded = modelcenter.WithOutboundPolicy(bounded, proofsClass(state.Proofs), func(call context.Context) error {
		return r.recheck(call, p.run, state.Proofs)
	})
	var permit *authorization.Permit
	if approved {
		permit, err = r.gateway.AuthorizeApproved(bounded, tool.name, request)
	} else {
		permit, err = r.gateway.Authorize(bounded, tool.name, request.Params)
	}
	var result toolResult
	if err == nil {
		var data []byte
		data, err = r.gateway.Execute(bounded, tool.name, request.Params, permit)
		if err == nil && (len(data) > 8*r.limits.resultBytes || json.Unmarshal(data, &result) != nil || len(result.Text) > 4*r.limits.resultBytes) {
			err = invalidRuntime("invalid tool output")
		}
	}
	record.Status = "completed"
	if err != nil {
		record.Status = "failed"
	}
	record.FinishedAt = time.Now()
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), r.center.storageTimeout)
	defer stop()
	if writeErr := r.center.registry.ToolFinished(persist, p.owner, record); writeErr != nil {
		return writeErr
	}
	r.center.audit.LogAuditEvent(persist, "execute", "ai_tool_execution", record.ID, "", record.Status)
	if emitErr := emit(Event{Type: "tool_completed", Run: p.run, Tool: &record}); emitErr != nil {
		return emitErr
	}
	if err != nil {
		return err
	}
	state.Proofs = append(state.Proofs, result.Proofs...)
	if err := r.recheck(ctx, p.run, state.Proofs); err != nil {
		return runtimeDenied()
	}
	state.Messages = append(state.Messages, modelcenter.Message{Role: "tool", ToolCallID: call.ID, Content: result.Text})
	return nil
}

func proofsClass(proofs []Proof) modelcenter.Classification {
	class := modelcenter.Internal
	for _, proof := range proofs {
		if authorization.ClassificationRank(proof.Classification) > authorization.ClassificationRank(string(class)) {
			class = modelcenter.Classification(proof.Classification)
		}
	}
	return class
}
