package server

import (
	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	knowledgev1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
	"log/slog"

	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/ratelimit"
	"github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer new a gRPC server.
func NewGRPCServer(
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
	retrieval *service.KnowledgeRetrievalService,
	aiSettings *service.AIRuntimeSettingsService,
	live *service.LiveAI,
	connectors *service.ConnectorService,
	logger *slog.Logger,
) *grpc.Server {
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
	middlewares = append(middlewares, live.Middleware())
	var opts = []grpc.ServerOption{
		grpc.Middleware(middlewares...),
	}
	if c.Grpc.Network != "" {
		opts = append(opts, grpc.Network(c.Grpc.Network))
	}
	if c.Grpc.Addr != "" {
		opts = append(opts, grpc.Address(c.Grpc.Addr))
	}
	if c.Grpc.Timeout != nil {
		opts = append(opts, grpc.Timeout(c.Grpc.Timeout.AsDuration()))
	}
	srv := grpc.NewServer(opts...)
	v1.RegisterTemperateServiceServer(srv, incident)
	aiv1.RegisterModelCenterServiceServer(srv, models)
	aiv1.RegisterAgentConversationServiceServer(srv, conversations)
	aiv1.RegisterAgentRegistryServiceServer(srv, agents)
	aiv1.RegisterAuthorizationServiceServer(srv, authorization)
	knowledgev1.RegisterKnowledgeGatewayServiceServer(srv, knowledge)
	knowledgev1.RegisterKnowledgeIndexServiceServer(srv, indexes)
	knowledgev1.RegisterKnowledgeRetrievalServiceServer(srv, retrieval)
	aiv1.RegisterAIRuntimeSettingsServiceServer(srv, aiSettings)
	aiv1.RegisterConnectorServiceServer(srv, connectors)
	return srv
}
