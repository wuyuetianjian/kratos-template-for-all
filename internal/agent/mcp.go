package agent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

const knowledgeTool = "knowledge_search"

var toolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type registeredTool struct {
	name, description string
	schema            json.RawMessage
	target            DatasetBinding
	requiresApproval  bool
	definition        authorization.ToolDefinition
	fingerprint       string
}

func compileMCP(settings []*conf.AgentRuntime_MCPTool, limits runtimeLimits) (map[string]registeredTool, error) {
	tools := make(map[string]registeredTool, len(settings))
	for i, item := range settings {
		tool, err := compileMCPTool(item, limits)
		if err != nil {
			return nil, fmt.Errorf("mcp_tools[%d]: %w", i, err)
		}
		if _, exists := tools[tool.name]; exists {
			return nil, invalidRuntime("duplicate MCP tool name")
		}
		tools[tool.name] = tool
	}
	return tools, nil
}

func compileMCPTool(cfg *conf.AgentRuntime_MCPTool, limits runtimeLimits) (registeredTool, error) {
	name := cfg.GetName()
	if !toolNamePattern.MatchString(name) || (name == knowledgeTool || name == webSearchTool) || !toolNamePattern.MatchString(cfg.GetRemoteName()) ||
		!validText(cfg.GetDescription(), 500) || !validText(cfg.GetSourceId(), 128) || !validText(cfg.GetDatasetId(), 255) ||
		!validText(cfg.GetResourceId(), 255) || authorization.ClassificationRank(cfg.GetClassification()) < 2 {
		return registeredTool{}, invalidRuntime("invalid MCP tool name, description, resource scope or classification")
	}
	schemaBytes := json.RawMessage(cfg.GetInputSchema())
	var schema jsonschema.Schema
	var fields struct {
		Type       string          `json:"type"`
		Additional json.RawMessage `json:"additionalProperties"`
	}
	if len(schemaBytes) > 8192 || json.Unmarshal(schemaBytes, &fields) != nil || fields.Type != "object" ||
		string(fields.Additional) != "false" || json.Unmarshal(schemaBytes, &schema) != nil {
		return registeredTool{}, invalidRuntime("input_schema must be an object that disallows additional properties")
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return registeredTool{}, invalidRuntime("invalid or non-local MCP input schema")
	}
	endpoint, err := url.Parse(cfg.GetEndpoint())
	token := cfg.GetAccessToken()
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || endpoint.Opaque != "" ||
		!validText(token, 4096) {
		return registeredTool{}, invalidRuntime("MCP requires an HTTPS endpoint and access token")
	}
	client, err := mcpClient(endpoint, cfg.GetCidrs(), token, limits)
	if err != nil {
		return registeredTool{}, err
	}
	scope := DatasetBinding{Source: cfg.GetSourceId(), Dataset: cfg.GetDatasetId()}
	target := authorization.Target{SourceID: scope.Source, DatasetID: scope.Dataset, ResourceID: cfg.GetResourceId(), Action: "tool"}
	fingerprint := canonicalDigest([]any{endpoint.String(), cfg.GetCidrs(), name, cfg.GetRemoteName(), schemaBytes, target, cfg.GetClassification(), sha256Hex([]byte(token))})
	return registeredTool{name: name, description: cfg.GetDescription(), schema: schemaBytes, target: scope, requiresApproval: true, fingerprint: fingerprint,
		definition: authorization.ToolDefinition{
			ApprovalRequired: true,
			Normalize: func(raw json.RawMessage) (authorization.ToolRequest, error) {
				if len(raw) > 8192 {
					return authorization.ToolRequest{}, invalidRuntime("invalid MCP tool arguments")
				}
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.UseNumber()
				var args map[string]any
				if decoder.Decode(&args) != nil || args == nil || reservedMCPArguments(args) {
					return authorization.ToolRequest{}, invalidRuntime("invalid MCP tool arguments")
				}
				data, err := json.Marshal(args)
				var validation map[string]any
				if err != nil || json.Unmarshal(data, &validation) != nil || resolved.Validate(validation) != nil {
					return authorization.ToolRequest{}, invalidRuntime("invalid MCP tool arguments")
				}
				return authorization.ToolRequest{Target: target, Params: data}, nil
			},
			Execute: func(ctx context.Context, request authorization.ToolRequest) ([]byte, error) {
				identity, ok := authorization.ToolIdentity(ctx)
				execution, hasExecution := ctx.Value(toolExecutionKey{}).(string)
				if !ok || !hasExecution || !validID(execution) {
					return nil, runtimeDenied()
				}
				deadline, _ := ctx.Deadline()
				envelope, err := json.Marshal(delegation{User: identity.UserID, Session: identity.SessionID, Agent: identity.AgentID,
					Run: identity.RunID, Model: identity.ModelID, Tool: cfg.GetRemoteName(), Target: request.Target, Audience: endpoint.String(),
					Execution: execution, Digest: sha256Hex(request.Params), ExpiresAt: minTimeValue(deadline, identity.Deadline).Unix()})
				if err != nil {
					return nil, err
				}
				h := hmac.New(sha256.New, []byte(token))
				_, _ = h.Write([]byte("temperate-mcp-delegation-v1\x00"))
				_, _ = h.Write(envelope)
				grant := base64.RawURLEncoding.EncodeToString(envelope) + "." + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
				session, err := mcp.NewClient(&mcp.Implementation{Name: "Temperate", Version: "1"}, nil).
					Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint.String(), HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
				if err != nil {
					return nil, runtimeDenied()
				}
				defer session.Close()
				result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: cfg.GetRemoteName(), Arguments: json.RawMessage(request.Params),
					Meta: mcp.Meta{"io.temperate/delegation": grant}})
				if err != nil || result == nil || result.IsError {
					return nil, runtimeDenied()
				}
				var text strings.Builder
				for _, item := range result.Content {
					value, ok := item.(*mcp.TextContent)
					if !ok || len(value.Text) > limits.resultBytes-text.Len() {
						return nil, runtimeDenied()
					}
					text.WriteString(value.Text)
				}
				if text.Len() == 0 {
					return nil, runtimeDenied()
				}
				readTarget := request.Target
				readTarget.Action = "retrieve"
				return json.Marshal(toolResult{Text: text.String(), Proofs: []Proof{{Tool: name, Target: readTarget, Classification: cfg.GetClassification()}}})
			},
		}}, nil
}

func reservedMCPArguments(input any) bool {
	switch value := input.(type) {
	case map[string]any:
		for key, child := range value {
			switch strings.ToLower(key) {
			case "user_id", "session_id", "actor_id", "agent_id", "run_id", "model_id", "source_id", "dataset_id", "resource_id",
				"authorization", "endpoint", "access_token", "command", "shell", "sql", "_meta":
				return true
			}
			if reservedMCPArguments(child) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(value, reservedMCPArguments)
	}
	return false
}

type delegation struct {
	User      int64                `json:"user_id"`
	Session   int64                `json:"session_id"`
	Agent     string               `json:"agent_id"`
	Run       string               `json:"run_id"`
	Model     string               `json:"model_id"`
	Tool      string               `json:"tool"`
	Target    authorization.Target `json:"target"`
	Audience  string               `json:"audience"`
	Execution string               `json:"execution_id"`
	Digest    string               `json:"arguments_sha256"`
	ExpiresAt int64                `json:"expires_at"`
}

type toolExecutionKey struct{}

func mcpClient(endpoint *url.URL, cidrs []string, token string, limits runtimeLimits) (*http.Client, error) {
	transport, err := guardedToolTransport(endpoint, cidrs)
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: limits.toolTimeout,
		Transport:     mcpTransport{base: transport, endpoint: endpoint.String(), token: token, limit: int64(4*limits.resultBytes + 65536)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func guardedToolTransport(endpoint *url.URL, cidrs []string) (*http.Transport, error) {
	var allowed []netip.Prefix
	for _, cidr := range cidrs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
			return nil, invalidRuntime("invalid tool CIDR")
		}
		allowed = append(allowed, prefix.Masked())
	}
	if len(allowed) == 0 {
		return nil, invalidRuntime("tool CIDR allowlist is required")
	}
	matches := func(ip netip.Addr) bool {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && ip.Zone() == "" && !slices.ContainsFunc(mcpDeny, func(p netip.Prefix) bool { return p.Contains(ip) }) &&
			slices.ContainsFunc(allowed, func(p netip.Prefix) bool { return p.Contains(ip) })
	}
	host, port := endpoint.Hostname(), endpoint.Port()
	if port == "" {
		port = "443"
	}
	if ip, err := netip.ParseAddr(host); err == nil && !matches(ip) {
		return nil, invalidRuntime("tool endpoint is outside the CIDR allowlist")
	}
	dialer := &net.Dialer{}
	transport := &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: 60 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		target, targetPort, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(target, host) || targetPort != port {
			return nil, runtimeDenied()
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, runtimeDenied()
		}
		for _, ip := range addresses {
			if matches(ip) {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
			}
		}
		return nil, runtimeDenied()
	}
	return transport, nil
}

type mcpTransport struct {
	base            http.RoundTripper
	endpoint, token string
	limit           int64
}

func (t mcpTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != t.endpoint {
		return nil, runtimeDenied()
	}
	trusted := req.Clone(req.Context())
	trusted.Header.Set("Authorization", "Bearer "+t.token)
	response, err := t.base.RoundTrip(trusted)
	if err == nil {
		response.Body = limitedMCPBody{Reader: io.LimitReader(response.Body, t.limit), Closer: response.Body}
	}
	return response, err
}

type limitedMCPBody struct {
	io.Reader
	io.Closer
}

var mcpDeny = []netip.Prefix{
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("fd00:ec2::254/128"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func minTimeValue(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

// ProbeMCP discovers the configured remote tool without executing it.
func ProbeMCP(ctx context.Context, runtime *conf.AgentRuntime, cfg *conf.AgentRuntime_MCPTool) error {
	limits := runtimeLimits{toolTimeout: runtime.GetToolTimeout().AsDuration(), resultBytes: int(runtime.GetToolResultMaxBytes())}
	if _, err := compileMCPTool(cfg, limits); err != nil {
		return err
	}
	endpoint, err := url.Parse(cfg.GetEndpoint())
	if err != nil {
		return err
	}
	httpClient, err := mcpClient(endpoint, cfg.GetCidrs(), cfg.GetAccessToken(), limits)
	if err != nil {
		return err
	}
	defer httpClient.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, limits.toolTimeout)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "Temperate", Version: "1"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint.String(), HTTPClient: httpClient, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return runtimeDenied()
	}
	defer session.Close()
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return runtimeDenied()
		}
		if tool != nil && tool.Name == cfg.GetRemoteName() {
			return nil
		}
	}
	return runtimeDenied()
}
