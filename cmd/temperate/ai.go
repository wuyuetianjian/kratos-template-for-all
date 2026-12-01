package main

import (
	"log/slog"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiconfig"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aifoundation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
)

func newLiveAI(settings *aiconfig.Center, server *conf.Server, storage *data.Data, user *biz.UseCase,
	audit biz.AuditLogRepo, logger *slog.Logger,
) (*service.LiveAI, error) {
	models, chats := data.NewModelRepo(storage), data.NewConversationRepo(storage)
	auth, ingest := data.NewAuthorizationRepo(storage, user), data.NewKnowledgeRepo(storage)
	indexes, sources := data.NewKnowledgeIndexRepo(storage), data.NewConnectorRepo(storage)
	adapters := modelcenter.NewAdapterRegistry()

	build := func(cfg *conf.AI) (*service.AIRuntime, error) {
		gate := aifoundation.NewGate(cfg)
		model, err := modelcenter.NewCenter(gate, models, cfg, adapters, user)
		if err != nil {
			return nil, err
		}
		chat, err := agent.NewCenter(gate, chats, model, cfg, user)
		if err != nil {
			return nil, err
		}
		registry, err := connector.NewRegistry(cfg)
		if err != nil {
			return nil, err
		}
		permissions, err := authorization.NewCenterWithConnectors(gate, auth, chat, audit, cfg, connector.Providers(registry))
		if err != nil {
			return nil, err
		}
		gateway, err := knowledge.NewCenter(gate, permissions, ingest, cfg, logger)
		if err != nil {
			return nil, err
		}
		retrieval, err := knowledge.NewRetrieval(gateway, indexes, model, cfg, logger)
		if err != nil {
			return nil, err
		}
		runner, err := agent.NewRuntime(chat, permissions, authorization.NewToolGateway(permissions), retrieval, cfg)
		if err != nil {
			return nil, err
		}
		return &service.AIRuntime{
			Models: model, Chat: chat, Agent: runner, Authorization: permissions, Knowledge: gateway,
			Retrieval: retrieval, Connectors: connector.NewManager(registry, sources, gateway, permissions, user, logger),
		}, nil
	}
	initial, err := build(aiconfig.Configuration(settings))
	if err != nil {
		return nil, err
	}
	live := service.NewLiveAI(initial, build, settings.Refresh, server.GetAiSettingsRefreshInterval().AsDuration(), logger)
	settings.EnableHotReload(live.Prepare)
	return live, nil
}
