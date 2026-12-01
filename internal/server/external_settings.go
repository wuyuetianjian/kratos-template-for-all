package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

type externalSettingsContextKey struct{}

func retainExternalSettingsConnection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPut && req.URL.Path == "/v1/ai/settings" ||
			(req.Method == http.MethodPost || req.Method == http.MethodPatch) && strings.HasPrefix(req.URL.Path, "/v1/ai/models") {
			ctx := req.Context()
			req = req.WithContext(context.WithValue(ctx, externalSettingsContextKey{}, ctx))
		}
		next.ServeHTTP(w, req)
	})
}

func externalSettingsDeadline(timeout time.Duration) middleware.Middleware {
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, ok := transport.FromServerContext(ctx)
			if !ok || timeout <= 0 {
				return handler(ctx, req)
			}
			switch tr.Operation() {
			case aiv1.OperationAIRuntimeSettingsServiceUpdateAIRuntimeSettings, aiv1.OperationModelCenterServiceCreateModel,
				aiv1.OperationModelCenterServiceUpdateModel, aiv1.OperationModelCenterServiceRotateModelKey,
				aiv1.OperationModelCenterServiceCheckModel:
			default:
				return handler(ctx, req)
			}
			original, ok := ctx.Value(externalSettingsContextKey{}).(context.Context)
			auth, _ := biz.AuthFromContext(ctx)
			if !ok || auth == nil || auth.IsServiceAccount {
				return handler(ctx, req)
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			deadline := time.Now().Add(timeout)
			if !auth.CredentialExpiresAt.IsZero() && auth.CredentialExpiresAt.Before(deadline) {
				deadline = auth.CredentialExpiresAt
			}
			call, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
			stop := context.AfterFunc(original, cancel)
			defer cancel()
			defer stop()
			if err := original.Err(); err != nil {
				return nil, err
			}
			return handler(call, req)
		}
	}
}
