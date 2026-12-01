package modelcenter

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

type Gateway interface {
	Resolver
	ResolveChat(context.Context, string) (Model, error)
	ChatModels(context.Context) ([]ChatOption, error)
	Chat(context.Context, string, Classification, ChatInput) (ChatOutput, error)
	StreamChat(context.Context, string, Classification, ChatInput, func(ChatDelta) error) error
	Embed(context.Context, string, Classification, []string) ([][]float64, error)
	Rerank(context.Context, string, Classification, string, []string, int) ([]PassageScore, error)
}

type cachedProvider struct {
	version int32
	adapter Adapters
	client  *http.Client
}

type outboundPolicyKey struct{}

type outboundPolicyContext struct {
	class Classification
	check func(context.Context) error
}

func WithOutboundPolicy(ctx context.Context, class Classification, check func(context.Context) error) context.Context {
	return context.WithValue(ctx, outboundPolicyKey{}, outboundPolicyContext{class: class, check: check})
}

type permitKey struct{}

type permit struct {
	id          string
	version     int32
	class       Classification
	probe       bool
	verify      func(context.Context) error
	indexWorker bool
}

type guardedRequester struct {
	center  *Center
	id      string
	version int32
	request requester
}

func (r guardedRequester) Post(ctx context.Context, path string, payload any, consume func(io.Reader) error) error {
	permit, ok := ctx.Value(permitKey{}).(permit)
	if !ok || permit.id != r.id || permit.version != r.version {
		return v1.ErrorModelAccessDenied("model execution requires a gateway permit")
	}
	if !permit.indexWorker {
		if err := r.center.checkUser(ctx); err != nil {
			return err
		}
	}
	if permit.verify != nil {
		if err := permit.verify(ctx); err != nil {
			return err
		}
	}
	if outbound, ok := ctx.Value(outboundPolicyKey{}).(outboundPolicyContext); ok && outbound.check != nil {
		if err := outbound.check(ctx); err != nil {
			return err
		}
	}
	record, err := r.center.get(ctx, r.id)
	if err != nil || record.Version != r.version {
		return v1.ErrorModelAccessDenied("model configuration changed")
	}
	if !permit.probe {
		endpoint, err := r.center.approvedEndpoint(record)
		if err != nil || (!permit.indexWorker && !biz.HasOperation(ctx, UseOperation)) || !endpoint.allows(permit.class) ||
			!slices.Contains(record.ApprovedClasses, permit.class) {
			r.center.auditEgress(ctx, record, permit.class, "denied")
			return v1.ErrorModelAccessDenied("model egress is denied")
		}
		defer r.center.auditEgress(ctx, record, permit.class, "allowed")
	}
	return r.request.Post(ctx, path, payload, consume)
}

func (c *Center) provider(record Record, endpoint *endpointRule) (Adapters, error) {
	if record.Definition.TimeoutSeconds == 0 || record.Definition.TimeoutSeconds > c.policy.maxTimeout {
		return Adapters{}, v1.ErrorModelAccessDenied("model timeout exceeds outbound policy")
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	old := c.cache[record.ID]
	if old.version == record.Version {
		return old.adapter, nil
	}
	factory := c.adapters[record.Definition.Provider]
	if factory == nil {
		return Adapters{}, v1.ErrorModelAccessDenied("model provider is unavailable")
	}
	key, err := c.keys.open(record.ID, record.EncryptedKey)
	if err != nil {
		return Adapters{}, err
	}
	client := endpoint.client(time.Duration(record.Definition.TimeoutSeconds) * time.Second)
	adapter, err := factory(record.Definition, guardedRequester{
		center: c, id: record.ID, version: record.Version,
		request: requester{endpoint: endpoint, client: client, key: key, maxBytes: c.policy.maxResponse},
	})
	if err != nil || !supportsKind(adapter, record.Definition.Kind) {
		client.CloseIdleConnections()
		return Adapters{}, unavailable()
	}
	if old.client != nil {
		old.client.CloseIdleConnections()
	}
	c.cache[record.ID] = cachedProvider{version: record.Version, adapter: adapter, client: client}
	return adapter, nil
}

func supportsKind(adapter Adapters, kind Kind) bool {
	switch kind {
	case LLM:
		return adapter.Chat != nil
	case Embedding:
		return adapter.Embedding != nil
	case Rerank:
		return adapter.Rerank != nil
	}
	return false
}

func (c *Center) invalidate(id string) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if existing, ok := c.cache[id]; ok {
		existing.client.CloseIdleConnections()
		delete(c.cache, id)
	}
}

func (c *Center) execution(ctx context.Context, kind Kind, id string, class Classification) (context.Context, Adapters, error) {
	if outbound, ok := ctx.Value(outboundPolicyKey{}).(outboundPolicyContext); ok &&
		authorization.ClassificationRank(string(outbound.class)) > authorization.ClassificationRank(string(class)) {
		class = outbound.class
	}
	record, err := c.resolve(ctx, kind, id)
	if err != nil {
		return ctx, Adapters{}, err
	}
	if pinned, ok := ctx.Value(modelVersionKey{}).(modelVersion); ok &&
		(pinned.id != record.ID || pinned.version != record.Version) {
		return ctx, Adapters{}, v1.ErrorVersionConflict("the model configuration changed")
	}
	endpoint, err := c.approvedEndpoint(record)
	if err != nil || !slices.Contains(record.ApprovedClasses, class) || !endpoint.allows(class) {
		c.auditEgress(ctx, record, class, "denied")
		return ctx, Adapters{}, v1.ErrorModelAccessDenied("model egress is denied")
	}
	adapter, err := c.provider(record, endpoint)
	if err != nil {
		return ctx, Adapters{}, err
	}
	return context.WithValue(ctx, permitKey{}, permit{id: record.ID, version: record.Version, class: class}), adapter, nil
}

func (c *Center) auditEgress(ctx context.Context, record Record, class Classification, decision string) {
	aiobservability.Event(ctx, "model_egress", decision)
	switch class {
	case Public, Internal, Confidential, Restricted:
	default:
		class = ""
	}
	detail, _ := json.Marshal(struct {
		Version        int32          `json:"version"`
		Kind           Kind           `json:"kind"`
		Classification Classification `json:"classification"`
		Decision       string         `json:"decision"`
	}{record.Version, record.Definition.Kind, class, decision})
	c.audit.LogAuditEvent(ctx, "model_egress", "ai_model", record.ID, "", string(detail))
}

func (c *Center) Chat(ctx context.Context, id string, class Classification, input ChatInput) (ChatOutput, error) {
	ctx, adapter, err := c.execution(ctx, LLM, id, class)
	if err != nil {
		return ChatOutput{}, err
	}
	return adapter.Chat.Generate(ctx, input)
}

func (c *Center) StreamChat(ctx context.Context, id string, class Classification, input ChatInput, emit func(ChatDelta) error) error {
	ctx, adapter, err := c.execution(ctx, LLM, id, class)
	if err != nil {
		return err
	}
	return adapter.Chat.Stream(ctx, input, emit)
}

func (c *Center) Embed(ctx context.Context, id string, class Classification, inputs []string) ([][]float64, error) {
	ctx, adapter, err := c.execution(ctx, Embedding, id, class)
	if err != nil {
		return nil, err
	}
	return adapter.Embedding.Embed(ctx, inputs)
}

// EmbedKnowledge authorizes only an internal indexing call with a current source
// and resource fence supplied by the knowledge worker.
func (c *Center) EmbedKnowledge(ctx context.Context, id string, version int32, class Classification, inputs []string, verify func(context.Context) error) ([][]float64, error) {
	if verify == nil || c.policy == nil {
		return nil, v1.ErrorModelAccessDenied("index worker authorization is required")
	}
	if err := verify(ctx); err != nil {
		return nil, err
	}
	record, err := c.get(ctx, id)
	if err != nil || record.Definition.Kind != Embedding || record.Version != version {
		return nil, v1.ErrorModelAccessDenied("pinned embedding model is unavailable")
	}
	endpoint, err := c.approvedEndpoint(record)
	if err != nil || !endpoint.allows(class) || !slices.Contains(record.ApprovedClasses, class) {
		c.auditEgress(ctx, record, class, "denied")
		return nil, v1.ErrorModelAccessDenied("embedding egress is denied")
	}
	adapter, err := c.provider(record, endpoint)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, permitKey{}, permit{id: id, version: version, class: class, verify: verify, indexWorker: true})
	return adapter.Embedding.Embed(ctx, inputs)
}

func (c *Center) Rerank(ctx context.Context, id string, class Classification, query string, documents []string, topN int) ([]PassageScore, error) {
	ctx, adapter, err := c.execution(ctx, Rerank, id, class)
	if err != nil {
		return nil, err
	}
	return adapter.Rerank.Rerank(ctx, query, documents, topN)
}

func (c *Center) RerankAuthorized(ctx context.Context, id string, class Classification, query string, documents []string, topN int, verify func(context.Context) error) ([]PassageScore, error) {
	ctx, adapter, err := c.execution(ctx, Rerank, id, class)
	if err != nil {
		return nil, err
	}
	active := ctx.Value(permitKey{}).(permit)
	active.verify = verify
	return adapter.Rerank.Rerank(context.WithValue(ctx, permitKey{}, active), query, documents, topN)
}

type CheckResult struct {
	Supported  bool
	Dimensions uint32
}

func (c *Center) Check(ctx context.Context, id string, version int32, capability string) (CheckResult, error) {
	if err := c.checkUser(ctx); err != nil {
		return CheckResult{}, err
	}
	record, err := c.get(ctx, id)
	if err != nil {
		return CheckResult{}, err
	}
	if version <= 0 || version != record.Version {
		return CheckResult{}, v1.ErrorVersionConflict("refresh the model version")
	}
	endpoint, err := c.policy.endpoint(record.Definition.BaseURL)
	if err != nil {
		return CheckResult{}, err
	}
	adapter, err := c.provider(record, endpoint)
	if err != nil {
		return CheckResult{}, err
	}
	ctx = context.WithValue(ctx, permitKey{}, permit{id: record.ID, version: record.Version, probe: true})
	return checkAdapter(ctx, record.Definition, adapter, capability)
}

// probeDefinition verifies an unsaved candidate using only fixed synthetic input.
func (c *Center) probeDefinition(ctx context.Context, definition Definition, key string) error {
	endpoint, err := c.policy.endpoint(definition.BaseURL)
	if err != nil {
		return err
	}
	factory := c.adapters[definition.Provider]
	if factory == nil {
		return v1.ErrorInvalidPayload("model provider is unavailable")
	}
	client := endpoint.client(time.Duration(definition.TimeoutSeconds) * time.Second)
	defer client.CloseIdleConnections()
	adapter, err := factory(definition, requester{endpoint: endpoint, client: client, key: key, maxBytes: c.policy.maxResponse})
	if err != nil || !supportsKind(adapter, definition.Kind) {
		return v1.ErrorInvalidPayload("model connection verification failed")
	}
	result, err := checkAdapter(ctx, definition, adapter, "connectivity")
	if err != nil || !result.Supported {
		return v1.ErrorInvalidPayload("model connection verification failed")
	}
	return nil
}

func checkAdapter(ctx context.Context, definition Definition, adapter Adapters, capability string) (CheckResult, error) {
	switch definition.Kind {
	case LLM:
		return checkChat(ctx, adapter.Chat, capability)
	case Embedding:
		if capability == "connectivity" || capability == "dimensions" {
			vectors, err := adapter.Embedding.Embed(ctx, []string{"Temperate synthetic embedding check"})
			if err != nil {
				return CheckResult{}, err
			}
			if len(vectors) != 1 || len(vectors[0]) != int(definition.Dimensions) {
				return CheckResult{}, unavailable()
			}
			return CheckResult{Supported: true, Dimensions: uint32(len(vectors[0]))}, nil
		}
	case Rerank:
		if capability == "connectivity" {
			scores, err := adapter.Rerank.Rerank(ctx, "blue", []string{"blue", "red"}, 1)
			if err != nil {
				return CheckResult{}, err
			}
			return CheckResult{Supported: len(scores) == 1}, nil
		}
	}
	return CheckResult{}, v1.ErrorInvalidPayload("capability is not applicable to this model kind")
}

func checkChat(ctx context.Context, adapter ChatModel, capability string) (CheckResult, error) {
	input := ChatInput{Messages: []Message{{Role: "user", Content: "Reply with OK."}}}
	switch capability {
	case "connectivity":
		output, err := adapter.Generate(ctx, input)
		return CheckResult{Supported: output.Message.Role == "assistant"}, err
	case "streaming":
		received := false
		err := adapter.Stream(ctx, input, func(chunk ChatDelta) error {
			received = received || chunk.Content != ""
			return nil
		})
		return CheckResult{Supported: received}, err
	case "tools":
		input.Messages[0].Content = "Call the temperate_check function."
		input.Tools = json.RawMessage(`[{"type":"function","function":{"name":"temperate_check","parameters":{"type":"object","properties":{}}}}]`)
		input.ToolChoice = json.RawMessage(`{"type":"function","function":{"name":"temperate_check"}}`)
		output, err := adapter.Generate(ctx, input)
		return CheckResult{Supported: slices.ContainsFunc(output.Message.ToolCalls, func(call ToolCall) bool {
			return call.Function.Name == "temperate_check" && json.Valid([]byte(call.Function.Arguments))
		})}, err
	case "structured":
		input.Messages[0].Content = "Return a JSON object with status set to OK."
		input.ResponseFormat = json.RawMessage(`{"type":"json_object"}`)
		output, err := adapter.Generate(ctx, input)
		var object map[string]any
		valid := json.Unmarshal([]byte(output.Message.Content), &object) == nil && object["status"] == "OK"
		return CheckResult{Supported: valid}, err
	}
	return CheckResult{}, v1.ErrorInvalidPayload("unknown chat capability")
}
