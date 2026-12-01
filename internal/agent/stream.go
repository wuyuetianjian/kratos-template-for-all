package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type Event struct {
	Approval                     *Approval
	Tool                         *ToolExecution
	Proofs                       []Proof
	Type, MessageID, Delta, Code string
	Run                          Run
}

var errRunNotActive = errors.New("agent run is no longer active")
var errRunStorage = errors.New("agent run status is unavailable")

func (c *Center) Stream(ctx context.Context, conversation Prepared, emit func(Event) error) {
	run := conversation.run
	if conversation.reused {
		_ = emit(Event{Type: "run_snapshot", Run: run})
		return
	}

	deadline, stopDeadline := context.WithDeadline(ctx, run.DeadlineAt)
	defer stopDeadline()
	execution, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	go c.watch(execution, cancel, conversation.owner, run.ID)

	messageID := uuid.NewString()
	var answer strings.Builder
	var usage *modelcenter.TokenUsage
	err := emit(Event{Type: "run_started", Run: run, MessageID: messageID})
	if err == nil {
		err = c.execute(execution, conversation, func(delta string, tokens *modelcenter.TokenUsage) error {
			if tokens != nil {
				usage = tokens
			}
			if delta == "" {
				return nil
			}
			if len(delta) > int(c.responseLimit)-answer.Len() || strings.ContainsRune(delta, 0) {
				return v1.ErrorPayloadTooLarge("model response exceeds chat limits")
			}
			answer.WriteString(delta)
			return emit(Event{Type: "text_delta", Run: run, MessageID: messageID, Delta: delta})
		})
	}
	status, code := outcome(context.Cause(execution), err, answer.Len())
	finishCtx, stopFinish := context.WithTimeout(context.WithoutCancel(ctx), c.storageTimeout)
	defer stopFinish()
	final, err := c.repo.Finish(finishCtx, conversation.owner, run.ID, status, code,
		Message{ID: messageID, Content: answer.String()}, usage)
	if err != nil {
		_ = emit(Event{Type: "error", Run: run, Code: "RUN_STATE_UNAVAILABLE"})
		return
	}
	c.audit.LogAuditEvent(finishCtx, "finish", "ai_run", final.ID, "", string(final.Status))
	if final.Usage != nil {
		_ = emit(Event{Type: "usage", Run: final})
	}
	switch final.Status {
	case Cancelled:
		_ = emit(Event{Type: "run_cancelled", Run: final})
	case Failed, TimedOut:
		_ = emit(Event{Type: "error", Run: final, Code: final.ErrorCode})
	}
	_ = emit(Event{Type: "run_finished", Run: final})
}

func (c *Center) execute(ctx context.Context, conversation Prepared, emit func(string, *modelcenter.TokenUsage) error) (err error) {
	defer func() {
		if recover() != nil {
			err = v1.ErrorAuthorizationUnavailable("agent execution failed")
		}
	}()
	run, err := c.repo.Run(ctx, conversation.owner, conversation.run.ID)
	if err != nil {
		return errRunStorage
	}
	if run.Status != Running {
		return errRunNotActive
	}
	history, err := c.repo.Messages(ctx, conversation.owner, run.ConversationID, 0, c.turns*2, true)
	if err != nil {
		return errRunStorage
	}
	if conversation.pageContext != "" {
		history = append(history, Message{Role: "system", Content: conversation.pageContext})
	}
	return runEino(ctx, c.models, run, history, conversation.message, emit)
}

func (c *Center) watch(ctx context.Context, cancel context.CancelCauseFunc, owner int64, id string) {
	ticker := time.NewTicker(c.cancelPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, stop := context.WithTimeout(ctx, c.storageTimeout)
			run, err := c.repo.Run(checkCtx, owner, id)
			stop()
			if err != nil {
				cancel(errRunStorage)
				return
			}
			if run.Status != Running {
				cancel(errRunNotActive)
				return
			}
		}
	}
}

func outcome(cause, err error, responseBytes int) (Status, string) {
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		return TimedOut, "RUN_TIMEOUT"
	case errors.Is(cause, context.Canceled), errors.Is(cause, errRunNotActive), errors.Is(err, errRunNotActive):
		return Cancelled, ""
	case errors.Is(cause, errRunStorage), errors.Is(err, errRunStorage):
		return Failed, "RUN_STATE_UNAVAILABLE"
	case err != nil, responseBytes == 0:
		return Failed, "MODEL_GENERATION_FAILED"
	default:
		return Completed, ""
	}
}
