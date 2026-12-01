package server

import (
	"io"
	"net/http"

	khttp "github.com/go-kratos/kratos/v3/transport/http"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
)

const connectorWebhook = "/v1/ai/connectors/{id}/webhook"

func connectorWebhookHandler(svc *service.ConnectorService, live *service.LiveAI) khttp.HandlerFunc {
	return func(ctx khttp.Context) error {
		// This route authenticates the source's exact body with HMAC.
		// It never accepts an authenticated user or a resource mutation.
		request := ctx.Request()
		body, err := io.ReadAll(http.MaxBytesReader(ctx.Response(), request.Body, connector.WebhookBodyLimit))
		if err != nil {
			return v1.ErrorPayloadTooLarge("Connector notification could not be read")
		}
		call, unbind := live.Pin(request.Context())
		defer unbind()
		err = svc.ReceiveWebhook(call, ctx.Vars().Get("id"),
			request.Header.Get("X-Temperate-Timestamp"), request.Header.Get("X-Temperate-Signature"), body)
		if err != nil {
			return err
		}
		ctx.Response().WriteHeader(http.StatusAccepted)
		return nil
	}
}
