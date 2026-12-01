package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	khttp "github.com/go-kratos/kratos/v3/transport/http"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
	"go.opentelemetry.io/otel/trace"
)

const chatStreamPath = "/v1/ai/chat"
const resumeStreamPath = "/v1/ai/runs/{id}/resume"

type chatConnectionContextKey struct{}

// Keep the original connection context before Kratos applies the unary deadline.
// Authentication still runs under the unary deadline.
func retainChatConnection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.URL.Path == chatStreamPath || (strings.HasPrefix(r.URL.Path, "/v1/ai/runs/") && strings.HasSuffix(r.URL.Path, "/resume"))) {
			original := r.Context()
			r = r.WithContext(context.WithValue(original, chatConnectionContextKey{}, original))
		}
		next.ServeHTTP(w, r)
	})
}

func chatStreamHandler(chat *service.ConversationService, resume bool) khttp.HandlerFunc {
	return func(ctx khttp.Context) error {
		chatRequest := &v1.ChatRequest{}
		resumeRequest := &v1.ResumeRunRequest{}
		var request any = chatRequest
		operation := v1.OperationAgentConversationServiceChat
		if resume {
			operation, request = v1.OperationAgentRegistryServiceResumeRun, resumeRequest
		}
		khttp.SetOperation(ctx, operation)
		handler := ctx.Middleware(func(authenticated context.Context, _ any) (any, error) {
			limit, heartbeat, err := chat.StreamSettings(authenticated)
			if err != nil {
				return nil, err
			}
			w, r := ctx.Response(), ctx.Request()
			_, ok := w.(http.Flusher)
			if !ok {
				return nil, v1.ErrorAuthorizationUnavailable("streaming response unavailable")
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(request); err != nil {
				return nil, chatBodyError(err)
			}
			if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
				return nil, chatBodyError(err)
			}
			original, ok := authenticated.Value(chatConnectionContextKey{}).(context.Context)
			if !ok {
				return nil, v1.ErrorAuthorizationUnavailable("chat connection context unavailable")
			}
			var prepared agent.Prepared
			if resume {
				prepared, err = chat.ResumeChat(authenticated, ctx.Vars().Get("id"), resumeRequest)
			} else {
				prepared, err = chat.BeginChat(authenticated, chatRequest)
			}
			if err != nil {
				return nil, err
			}

			auth, _ := biz.AuthFromContext(authenticated)
			connection := biz.WithAuthContext(trace.ContextWithSpan(original, trace.SpanFromContext(authenticated)), auth)
			connection, unbind := service.BindPinnedAIRuntime(connection, authenticated)
			defer unbind()
			serveChatStream(connection, w, heartbeat, func(runContext context.Context, emit func(service.StreamEvent) error) {
				chat.StreamChat(runContext, prepared, emit)
			})
			return nil, nil
		})
		_, err := handler(ctx, request)
		return err
	}
}

func chatBodyError(err error) error {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return v1.ErrorPayloadTooLarge("chat request is too large")
	}
	return v1.ErrorInvalidPayload("invalid chat request")
}

func serveChatStream(ctx context.Context, w http.ResponseWriter, heartbeat time.Duration,
	produce func(context.Context, func(service.StreamEvent) error),
) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan service.StreamEvent, 1)
	go func() {
		defer close(events)
		produce(ctx, func(event service.StreamEvent) error {
			select {
			case events <- event:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()

	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache, no-store")
	header.Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	write := func(frame string) error {
		if err := controller.SetWriteDeadline(time.Now().Add(heartbeat)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
		if frame != "" {
			if _, err := io.WriteString(w, frame); err != nil {
				return err
			}
		}
		return controller.Flush()
	}
	w.WriteHeader(http.StatusOK)
	if err := write(""); err != nil {
		return
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	sequence := 0
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			payload, err := json.Marshal(event.Data)
			if err != nil {
				return
			}
			sequence++
			if err := write(fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", sequence, event.Type, payload)); err != nil {
				return
			}
		case <-ticker.C:
			if err := write(": heartbeat\n\n"); err != nil {
				return
			}
		}
	}
}
