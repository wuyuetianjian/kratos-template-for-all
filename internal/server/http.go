package server

import (
	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	knowledgev1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/weborigin"
	"log/slog"

	"github.com/go-kratos/kratos/v3/log"
	"github.com/go-kratos/kratos/v3/middleware"

	"github.com/go-kratos/kratos/v3/middleware/ratelimit"
	"github.com/go-kratos/kratos/v3/middleware/validate"
	"github.com/go-kratos/kratos/v3/transport/http"

	"go.einride.tech/aip/fieldbehavior"
	"google.golang.org/protobuf/proto"
)

// NewHTTPServer new an HTTP server.
func NewHTTPServer(
	c *conf.Server,
	data *conf.Data,
	metrics *Metrics,
	tracing *Tracing,
	auth *biz.UseCase,
	incident *service.IncidentService,
	models *service.ModelService,
	conversations *service.ConversationService,
	agents *service.AgentRegistryService,
	authorization *service.AuthorizationService,
	knowledge *service.KnowledgeService,
	indexes *service.KnowledgeIndexService,
	aiSettings *service.AIRuntimeSettingsService,
	live *service.LiveAI,
	connectors *service.ConnectorService,
	origins *weborigin.Policy,
	logger *slog.Logger,
) *http.Server {
	if logger == nil {
		logger = log.Default()
	}
	middlewares := []middleware.Middleware{requestTelemetry(logger, tracing.Enabled())}
	if metrics.Enabled() {
		middlewares = append(middlewares, metrics.Middleware())
	}
	api := data.GetApi()
	if api.GetRatelimit() {
		middlewares = append(middlewares, ratelimit.Server())
	}
	if api.GetAuth() {
		middlewares = append(middlewares, selectedAuthMiddleware(api.GetSigningMethod(), api.GetJwtKey(), auth, auth, auth))
	}
	middlewares = append(middlewares,
		externalSettingsDeadline(c.GetHttp().GetExternalSettingsTimeout().AsDuration()),
		live.Middleware(),
		validate.Validator(func(req any) error {
			if msg, ok := req.(proto.Message); ok {
				if err := fieldbehavior.ValidateRequiredFields(msg); err != nil {
					return err
				}
			}
			return nil
		}),
	)
	var opts = []http.ServerOption{
		http.Middleware(middlewares...),
		http.Filter(origins.CORSFilter, retainChatConnection, retainExternalSettingsConnection, limitAuthorizationBody(authorization), knowledgeHTTP(knowledge)),
	}
	if c.Http.Network != "" {
		opts = append(opts, http.Network(c.Http.Network))
	}
	if c.Http.Addr != "" {
		opts = append(opts, http.Address(c.Http.Addr))
	}
	if c.Http.Timeout != nil {
		opts = append(opts, http.Timeout(c.Http.Timeout.AsDuration()))
	}
	srv := http.NewServer(opts...)
	if metrics.Enabled() {
		srv.Handle(metrics.Path(), metrics.Handler())
	}
	v1.RegisterTemperateServiceHTTPServer(srv, incident)
	aiv1.RegisterModelCenterServiceHTTPServer(srv, models)
	aiv1.RegisterAgentConversationServiceHTTPServer(srv, conversations)
	aiv1.RegisterAgentRegistryServiceHTTPServer(srv, agents)
	aiv1.RegisterAuthorizationServiceHTTPServer(srv, authorization)
	knowledgev1.RegisterKnowledgeGatewayServiceHTTPServer(srv, knowledge)
	knowledgev1.RegisterKnowledgeIndexServiceHTTPServer(srv, indexes)
	aiv1.RegisterAIRuntimeSettingsServiceHTTPServer(srv, aiSettings)
	aiv1.RegisterConnectorServiceHTTPServer(srv, connectors)
	srv.Route("").POST(connectorWebhook, connectorWebhookHandler(connectors, live))
	srv.Route("").POST(chatStreamPath, chatStreamHandler(conversations, false))
	srv.Route("").POST(resumeStreamPath, chatStreamHandler(conversations, true))
	srv.HandlePrefix("/v1/sso/login/", newSSOLoginHandler(auth, origins))
	srv.HandlePrefix("/v1/sso/callback/", newSSOCallbackHandler(auth, origins))
	srv.HandlePrefix("/v1/sso/slo/", newSSOLogoutCallbackHandler(auth, origins))
	srv.HandleFunc("/v1/ws", newWSHandler(data, auth))
	return srv
}
