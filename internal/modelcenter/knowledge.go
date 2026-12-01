package modelcenter

import (
	"context"
	"slices"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

func (c *Center) ValidateRetrievalModels(ctx context.Context, config *conf.AI) error {
	settings := config.GetRetrieval()
	if !settings.GetEnabled() {
		return nil
	}
	policy, err := newOutboundPolicy(config.GetModelCenter())
	if err != nil {
		return v1.ErrorInvalidPayload("model_center: %v", err)
	}
	candidate := Center{policy: policy, repo: c.repo}
	embed, err := candidate.get(ctx, settings.GetEmbeddingModelId())
	if err != nil || embed.Version != settings.GetEmbeddingModelVersion() || embed.Definition.Kind != Embedding ||
		embed.Definition.Dimensions != settings.GetDimensions() {
		return v1.ErrorInvalidPayload("retrieval: embedding model ID, version and dimensions must match the model registry")
	}
	ep, err := candidate.approvedEndpoint(embed)
	if err != nil {
		return v1.ErrorInvalidPayload("retrieval: approve and enable the embedding model before saving")
	}
	for _, scope := range settings.GetScopes() {
		class := Classification(scope.GetMaxClassification())
		if class == Public {
			class = Internal
		}
		if !endpointApprovedClass(ep, embed, class) {
			return v1.ErrorInvalidPayload("retrieval: the embedding model must be approved for the configured query classification")
		}
	}
	if settings.GetRerankModelId() == "" {
		return nil
	}
	rerank, err := candidate.get(ctx, settings.GetRerankModelId())
	if err != nil || rerank.Version != settings.GetRerankModelVersion() || rerank.Definition.Kind != Rerank {
		return v1.ErrorInvalidPayload("retrieval: rerank model ID and version must match the model registry")
	}
	ep, err = candidate.approvedEndpoint(rerank)
	if err != nil {
		return v1.ErrorInvalidPayload("retrieval: approve and enable the rerank model before saving")
	}
	for _, scope := range settings.GetScopes() {
		class := Classification(scope.GetMaxClassification())
		if class == Public {
			class = Internal
		}
		if !endpointApprovedClass(ep, rerank, class) {
			return v1.ErrorInvalidPayload("retrieval: the rerank model must be approved for the configured query classification")
		}
	}
	return nil
}

func endpointApprovedClass(endpoint *endpointRule, record Record, class Classification) bool {
	return endpoint.allows(class) && slices.Contains(record.ApprovedClasses, class)
}
