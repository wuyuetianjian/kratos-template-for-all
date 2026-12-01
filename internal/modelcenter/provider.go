package modelcenter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
)

const OpenAICompatible = "openai_compatible"

type ToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type ChatInput struct {
	MaxTokens      uint32
	Messages       []Message
	Tools          json.RawMessage
	ToolChoice     json.RawMessage
	ResponseFormat json.RawMessage
}

type TokenUsage struct {
	Input  int64 `json:"prompt_tokens"`
	Output int64 `json:"completion_tokens"`
	Total  int64 `json:"total_tokens"`
}

type ChatOutput struct {
	Usage        *TokenUsage `json:"-"`
	Message      Message     `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type ChatToolDelta struct {
	Index int `json:"index"`
	ToolCall
}

type ChatDelta struct {
	Usage     *TokenUsage     `json:"-"`
	Content   string          `json:"content"`
	ToolCalls []ChatToolDelta `json:"tool_calls"`
}

type PassageScore struct {
	Index int
	Score float64
}

type ChatModel interface {
	Generate(context.Context, ChatInput) (ChatOutput, error)
	Stream(context.Context, ChatInput, func(ChatDelta) error) error
}

type EmbeddingModel interface {
	Embed(context.Context, []string) ([][]float64, error)
}

type RerankModel interface {
	Rerank(ctx context.Context, query string, documents []string, topN int) ([]PassageScore, error)
}

// Requester is the only network capability supplied to an adapter. The core
// controls the endpoint, credential, limits and connection policy.
type Requester interface {
	Post(ctx context.Context, path string, payload any, consume func(io.Reader) error) error
}

type Adapters struct {
	Chat      ChatModel
	Embedding EmbeddingModel
	Rerank    RerankModel
}

type AdapterFactory func(Definition, Requester) (Adapters, error)

type AdapterRegistry map[string]AdapterFactory

func NewAdapterRegistry() AdapterRegistry {
	return AdapterRegistry{OpenAICompatible: newOpenAICompatible}
}

// With adds a trusted in-process adapter at startup and returns a separate registry.
func (r AdapterRegistry) With(name string, factory AdapterFactory) (AdapterRegistry, error) {
	if strings.TrimSpace(name) != name || name == "" || len(name) > 64 || factory == nil || r[name] != nil {
		return nil, v1.ErrorInvalidPayload("invalid or duplicate adapter registration")
	}
	result := make(AdapterRegistry, len(r)+1)
	for key, value := range r {
		result[key] = value
	}
	result[name] = factory
	return result, nil
}

type requester struct {
	endpoint *endpointRule
	client   *http.Client
	key      string
	maxBytes int64
}

func (r requester) Post(ctx context.Context, path string, payload any, consume func(io.Reader) error) error {
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, "%\\?#:") {
			return v1.ErrorInvalidPayload("invalid provider operation")
		}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return v1.ErrorInvalidPayload("invalid model request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint.baseURL+"/"+path, bytes.NewReader(data))
	if err != nil {
		return unavailable()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if r.key != "" {
		req.Header.Set("Authorization", "Bearer "+r.key)
	}
	response, err := r.client.Do(req)
	if err != nil {
		return unavailable()
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return unavailable()
	}
	reader := &io.LimitedReader{R: response.Body, N: r.maxBytes + 1}
	if err := consume(reader); err != nil {
		return err
	}
	if reader.N <= 0 {
		return unavailable()
	}
	return nil
}

type openAICompatible struct {
	definition Definition
	request    Requester
}

func newOpenAICompatible(definition Definition, request Requester) (Adapters, error) {
	adapter := &openAICompatible{definition: definition, request: request}
	switch definition.Kind {
	case LLM:
		return Adapters{Chat: adapter}, nil
	case Embedding:
		return Adapters{Embedding: adapter}, nil
	case Rerank:
		return Adapters{Rerank: adapter}, nil
	default:
		return Adapters{}, v1.ErrorInvalidPayload("unknown model kind")
	}
}

type chatRequest struct {
	Model          string             `json:"model"`
	Messages       []Message          `json:"messages"`
	Tools          json.RawMessage    `json:"tools,omitempty"`
	ToolChoice     json.RawMessage    `json:"tool_choice,omitempty"`
	ResponseFormat json.RawMessage    `json:"response_format,omitempty"`
	Temperature    *float64           `json:"temperature,omitempty"`
	MaxTokens      uint32             `json:"max_tokens,omitempty"`
	Stream         bool               `json:"stream,omitempty"`
	StreamOptions  *chatStreamOptions `json:"stream_options,omitempty"`
}

func (a *openAICompatible) chatRequest(input ChatInput, stream bool) chatRequest {
	request := chatRequest{
		Model: a.definition.ModelID, Messages: input.Messages, Tools: input.Tools, ToolChoice: input.ToolChoice,
		ResponseFormat: input.ResponseFormat, Temperature: a.definition.Temperature,
		MaxTokens: a.definition.MaxTokens, Stream: stream,
	}
	if input.MaxTokens != 0 && (request.MaxTokens == 0 || input.MaxTokens < request.MaxTokens) {
		request.MaxTokens = input.MaxTokens
	}
	if stream && a.definition.ReportStreamUsage {
		request.StreamOptions = &chatStreamOptions{IncludeUsage: true}
	}
	return request
}

type chatStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

func (a *openAICompatible) Generate(ctx context.Context, input ChatInput) (ChatOutput, error) {
	if len(input.Messages) == 0 {
		return ChatOutput{}, v1.ErrorInvalidPayload("chat messages are required")
	}
	var reply struct {
		Choices []ChatOutput   `json:"choices"`
		Usage   *providerUsage `json:"usage"`
	}
	err := a.request.Post(ctx, "chat/completions", a.chatRequest(input, false), decode(&reply))
	if err != nil {
		return ChatOutput{}, err
	}
	if len(reply.Choices) != 1 || reply.Choices[0].Message.Role != "assistant" {
		return ChatOutput{}, unavailable()
	}
	reply.Choices[0].Usage = validUsage(reply.Usage)
	return reply.Choices[0], nil
}

func (a *openAICompatible) Stream(ctx context.Context, input ChatInput, emit func(ChatDelta) error) error {
	if len(input.Messages) == 0 || emit == nil {
		return v1.ErrorInvalidPayload("chat messages and a stream consumer are required")
	}
	return a.request.Post(ctx, "chat/completions", a.chatRequest(input, true), func(reader io.Reader) error {
		scanner := bufio.NewScanner(reader)
		if bounded, ok := reader.(*io.LimitedReader); ok {
			scanner.Buffer(nil, int(min(bounded.N, int64(math.MaxInt))))
		}
		var data []string
		for scanner.Scan() {
			line := scanner.Text()
			if value, ok := strings.CutPrefix(line, "data:"); ok {
				data = append(data, strings.TrimPrefix(value, " "))
			}
			if line != "" || len(data) == 0 {
				continue
			}
			payload := strings.Join(data, "\n")
			data = data[:0]
			if payload == "[DONE]" {
				return nil
			}
			var chunk struct {
				Error   json.RawMessage `json:"error"`
				Usage   *providerUsage  `json:"usage"`
				Choices []struct {
					Delta ChatDelta `json:"delta"`
				} `json:"choices"`
			}
			if json.Unmarshal([]byte(payload), &chunk) != nil || len(chunk.Error) > 0 {
				return unavailable()
			}
			if usage := validUsage(chunk.Usage); usage != nil {
				if err := emit(ChatDelta{Usage: usage}); err != nil {
					return err
				}
			}
			for _, choice := range chunk.Choices {
				if choice.Delta.Content != "" || len(choice.Delta.ToolCalls) > 0 {
					if err := emit(choice.Delta); err != nil {
						return err
					}
				}
			}
		}
		return unavailable()
	})
}

func (a *openAICompatible) Embed(ctx context.Context, inputs []string) ([][]float64, error) {
	if len(inputs) == 0 {
		return nil, v1.ErrorInvalidPayload("embedding input is required")
	}
	payload := struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}{a.definition.ModelID, inputs}
	var reply struct {
		Data []struct {
			Index  *int      `json:"index"`
			Vector []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := a.request.Post(ctx, "embeddings", payload, decode(&reply)); err != nil {
		return nil, err
	}
	if len(reply.Data) != len(inputs) {
		return nil, unavailable()
	}
	vectors := make([][]float64, len(inputs))
	for _, item := range reply.Data {
		if item.Index == nil || *item.Index < 0 || *item.Index >= len(inputs) ||
			vectors[*item.Index] != nil || len(item.Vector) != int(a.definition.Dimensions) {
			return nil, unavailable()
		}
		var nonzero bool
		for _, value := range item.Vector {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return nil, unavailable()
			}
			nonzero = nonzero || value != 0
		}
		if !nonzero {
			return nil, unavailable()
		}
		vectors[*item.Index] = item.Vector
	}
	return vectors, nil
}

func (a *openAICompatible) Rerank(ctx context.Context, query string, documents []string, topN int) ([]PassageScore, error) {
	if query == "" || topN < 1 || topN > len(documents) {
		return nil, v1.ErrorInvalidPayload("invalid rerank request")
	}
	payload := struct {
		Model     string   `json:"model"`
		Query     string   `json:"query"`
		Documents []string `json:"documents"`
		TopN      int      `json:"top_n"`
	}{a.definition.ModelID, query, documents, topN}
	var reply struct {
		Results []struct {
			Index *int     `json:"index"`
			Score *float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if err := a.request.Post(ctx, "rerank", payload, decode(&reply)); err != nil {
		return nil, err
	}
	if len(reply.Results) != topN {
		return nil, unavailable()
	}
	scores := make([]PassageScore, 0, len(reply.Results))
	seen := make(map[int]struct{}, len(reply.Results))
	for _, item := range reply.Results {
		if item.Index == nil || item.Score == nil || *item.Index < 0 || *item.Index >= len(documents) ||
			math.IsNaN(*item.Score) || math.IsInf(*item.Score, 0) {
			return nil, unavailable()
		}
		if _, duplicate := seen[*item.Index]; duplicate {
			return nil, unavailable()
		}
		seen[*item.Index] = struct{}{}
		scores = append(scores, PassageScore{Index: *item.Index, Score: *item.Score})
	}
	return scores, nil
}

func decode(target any) func(io.Reader) error {
	return func(reader io.Reader) error {
		decoder := json.NewDecoder(reader)
		if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
			return unavailable()
		}
		return nil
	}
}

func unavailable() error {
	return v1.ErrorAuthorizationUnavailable("model provider request failed")
}

type providerUsage struct {
	Input  *int64 `json:"prompt_tokens"`
	Output *int64 `json:"completion_tokens"`
	Total  *int64 `json:"total_tokens"`
}

func validUsage(usage *providerUsage) *TokenUsage {
	if usage == nil || usage.Input == nil || usage.Output == nil || usage.Total == nil ||
		*usage.Input < 0 || *usage.Output < 0 || *usage.Total < 0 {
		return nil
	}
	return &TokenUsage{Input: *usage.Input, Output: *usage.Output, Total: *usage.Total}
}
