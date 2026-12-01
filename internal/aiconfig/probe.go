package aiconfig

import (
	"context"
	"slices"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"
)

type VerifyConnectorAccounts func(context.Context, *conf.ConnectorSettings_Connector) error

func probeConnections(ctx context.Context, prior, next *conf.AI, accounts VerifyConnectorAccounts) error {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	add := func(section string, index int, verify func(context.Context) error) {
		group.Go(func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := verify(ctx); err != nil {
				if index >= 0 {
					return v1.ErrorInvalidPayload("%s[%d]: connection verification failed", section, index)
				}
				return v1.ErrorInvalidPayload("%s: connection verification failed", section)
			}
			return nil
		})
	}

	knowledgeBefore, knowledgeNext := prior.GetKnowledge(), next.GetKnowledge()
	if knowledgeNext.GetObjectEndpoint() != "" && (enabledNow(prior, next, knowledgeBefore.GetEnabled(), knowledgeNext.GetEnabled()) ||
		!slices.Equal(knowledgeBefore.GetObjectCidrs(), knowledgeNext.GetObjectCidrs()) ||
		knowledgeBefore.GetObjectEndpoint() != knowledgeNext.GetObjectEndpoint() ||
		knowledgeBefore.GetObjectTls() != knowledgeNext.GetObjectTls() || knowledgeBefore.GetBucket() != knowledgeNext.GetBucket() ||
		knowledgeBefore.GetRegion() != knowledgeNext.GetRegion() || knowledgeBefore.GetStorageAccessKey() != knowledgeNext.GetStorageAccessKey() ||
		knowledgeBefore.GetStorageSecretKey() != knowledgeNext.GetStorageSecretKey()) {
		add("knowledge.object_endpoint", -1, func(ctx context.Context) error { return knowledge.ProbeObjectStore(ctx, knowledgeNext) })
	}

	vectorBefore, vectorNext := prior.GetRetrieval(), next.GetRetrieval()
	if vectorNext.GetVectorUrl() != "" && (enabledNow(prior, next, vectorBefore.GetEnabled(), vectorNext.GetEnabled()) ||
		vectorBefore.GetVectorUrl() != vectorNext.GetVectorUrl() || !slices.Equal(vectorBefore.GetVectorCidrs(), vectorNext.GetVectorCidrs()) ||
		vectorBefore.GetVectorApiKey() != vectorNext.GetVectorApiKey()) {
		add("retrieval.vector_url", -1, func(ctx context.Context) error { return knowledge.ProbeVectorStore(ctx, vectorNext) })
	}

	webBefore, webNext := prior.GetWebSearch(), next.GetWebSearch()
	webEndpointChanged := webBefore.GetEndpoint() != webNext.GetEndpoint() || !slices.Equal(webBefore.GetCidrs(), webNext.GetCidrs())
	webKeyChanged := webBefore.GetApiKey() != webNext.GetApiKey()
	clearingDisabledWebKey := !webNext.GetEnabled() && !webEndpointChanged && webKeyChanged && webNext.GetApiKey() == ""
	if webNext.GetEndpoint() != "" && !clearingDisabledWebKey &&
		(enabledNow(prior, next, webBefore.GetEnabled(), webNext.GetEnabled()) || webEndpointChanged || webKeyChanged) {
		add("web_search.endpoint", -1, func(ctx context.Context) error {
			return agent.ProbeWebSearch(ctx, webNext, next.GetRuntime().GetToolTimeout().AsDuration())
		})
	}

	authBefore, authNext := prior.GetAuthorization(), next.GetAuthorization()
	for index, provider := range authNext.GetProviders() {
		if unchanged(authBefore.GetProviders(), provider, (*conf.AuthorizationCenter_Provider).GetId) &&
			!enabledNow(prior, next, authBefore.GetEnabled(), authNext.GetEnabled()) {
			continue
		}
		add("authorization.providers", index, func(ctx context.Context) error { return authorization.ProbeProvider(ctx, authNext, provider) })
	}

	runtimeBefore, runtimeNext := prior.GetRuntime(), next.GetRuntime()
	for index, tool := range runtimeNext.GetMcpTools() {
		if unchanged(runtimeBefore.GetMcpTools(), tool, (*conf.AgentRuntime_MCPTool).GetName) &&
			!enabledNow(prior, next, runtimeBefore.GetEnabled(), runtimeNext.GetEnabled()) {
			continue
		}
		add("runtime.mcp_tools", index, func(ctx context.Context) error { return agent.ProbeMCP(ctx, runtimeNext, tool) })
	}

	connectorsBefore, connectorsNext := prior.GetConnectors(), next.GetConnectors()
	for index, instance := range connectorsNext.GetInstances() {
		if unchanged(connectorsBefore.GetInstances(), instance, (*conf.ConnectorSettings_Connector).GetId) &&
			!enabledNow(prior, next, connectorsBefore.GetEnabled(), connectorsNext.GetEnabled()) {
			continue
		}
		add("connectors.instances", index, func(ctx context.Context) error {
			if err := accounts(ctx, instance); err != nil {
				return err
			}
			return connector.Probe(ctx, next, instance)
		})
	}
	return group.Wait()
}

func enabledNow(prior, next *conf.AI, before, after bool) bool {
	return next.GetEnabled() && after && (!prior.GetEnabled() || !before)
}

func unchanged[T proto.Message](items []T, candidate T, key func(T) string) bool {
	return slices.ContainsFunc(items, func(item T) bool { return key(item) == key(candidate) && proto.Equal(item, candidate) })
}
