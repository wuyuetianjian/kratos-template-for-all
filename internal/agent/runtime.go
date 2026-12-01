package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type Runtime struct {
	center    *Center
	auth      *authorization.Center
	gateway   *authorization.ToolGateway
	retrieval *knowledge.Retrieval
	limits    runtimeLimits
	tools     map[string]registeredTool
}

type toolResult struct {
	Text   string
	Proofs []Proof
}

func NewRuntime(center *Center, auth *authorization.Center, gateway *authorization.ToolGateway, retrieval *knowledge.Retrieval, config *conf.AI) (*Runtime, error) {
	r := &Runtime{center: center, auth: auth, gateway: gateway, retrieval: retrieval, limits: center.runtime}
	if !r.limits.enabled {
		return r, nil
	}
	if center.registry == nil {
		return nil, errors.New("Agent registry storage is unavailable")
	}
	var err error
	r.tools, err = compileMCP(config.GetRuntime().GetMcpTools(), r.limits)
	if err != nil {
		return nil, err
	}
	for name, tool := range r.tools {
		tool.definition.Resolve = r.auth.ResourceTarget
		r.tools[name] = tool
	}
	if config.GetRetrieval().GetEnabled() {
		r.tools[knowledgeTool] = r.knowledgeAdapter()
	}
	if config.GetWebSearch().GetEnabled() {
		search, err := newWebSearch(config.GetWebSearch(), r.limits.toolTimeout)
		if err != nil {
			return nil, err
		}
		r.tools[webSearchTool] = r.webSearchAdapter(config.GetWebSearch(), search)
	}
	for name, tool := range r.tools {
		r.gateway, err = r.gateway.WithTool(name, tool.definition)
		if err != nil {
			return nil, err
		}
	}
	return r, nil
}

type searchArguments struct {
	Source  string `json:"source_id"`
	Dataset string `json:"dataset_id"`
	Query   string `json:"query"`
	TopK    int    `json:"top_k,omitempty"`
}

func (r *Runtime) knowledgeAdapter() registeredTool {
	return registeredTool{name: knowledgeTool, description: "Search one authorized knowledge dataset for relevant source excerpts.",
		schema: json.RawMessage(`{"type":"object","properties":{"source_id":{"type":"string"},"dataset_id":{"type":"string"},"query":{"type":"string"},"top_k":{"type":"integer","minimum":1}},"required":["source_id","dataset_id","query"],"additionalProperties":false}`),
		definition: authorization.ToolDefinition{DatasetScope: true,
			Normalize: func(raw json.RawMessage) (authorization.ToolRequest, error) {
				var input searchArguments
				decoder := json.NewDecoder(strings.NewReader(string(raw)))
				decoder.DisallowUnknownFields()
				if decoder.Decode(&input) != nil || !validText(input.Source, 128) || !validText(input.Dataset, 255) ||
					strings.TrimSpace(input.Query) == "" || len(input.Query) > 8192 || input.TopK < 0 {
					return authorization.ToolRequest{}, invalidRuntime("invalid knowledge search arguments")
				}
				data, err := json.Marshal(input)
				return authorization.ToolRequest{Target: authorization.Target{SourceID: input.Source, DatasetID: input.Dataset, Action: "retrieve"}, Params: data}, err
			},
			Execute: func(ctx context.Context, request authorization.ToolRequest) ([]byte, error) {
				var input searchArguments
				if json.Unmarshal(request.Params, &input) != nil {
					return nil, invalidRuntime("invalid knowledge search arguments")
				}
				hits, err := r.retrieval.HybridSearch(ctx, knowledge.SearchRequest{Source: input.Source, Datasets: []string{input.Dataset}, Query: input.Query, TopK: input.TopK})
				if err != nil {
					return nil, err
				}
				type excerpt struct {
					Title   string `json:"title"`
					Content string `json:"content"`
				}
				texts := make([]excerpt, 0, len(hits))
				var proofs []Proof
				bytesUsed := 0
				for _, hit := range hits {
					cost := len(hit.Content) + len(hit.Title)
					if cost > r.limits.resultBytes-bytesUsed {
						break
					}
					bytesUsed += cost
					texts = append(texts, excerpt{Title: hit.Title, Content: hit.Content})
					proofs = append(proofs, Proof{Tool: knowledgeTool, Target: authorization.Target{
						SourceID: hit.SystemID, DatasetID: hit.DatasetID, ResourceID: hit.ResourceID, Action: "retrieve",
						ContentVersion: hit.ContentVersion, ACLVersion: hit.ACLVersion, Epoch: hit.Epoch,
					}, Classification: hit.Classification, ChunkID: hit.ChunkID, Title: hit.Title, URL: hit.ResourceURL})
				}
				data, err := json.Marshal(texts)
				if err != nil {
					return nil, err
				}
				return json.Marshal(toolResult{Text: string(data), Proofs: proofs})
			},
		}}
}

func (r *Runtime) AvailableTools(ctx context.Context, id string) ([]registeredTool, error) {
	if err := r.auth.RequireUserOperation(ctx, string(authorization.RunAgent)); err != nil {
		return nil, err
	}
	profile, err := r.center.activeProfile(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := r.auth.RequireUserOperation(ctx, authorization.ToolOperation); err != nil {
		return nil, nil
	}
	var tools []registeredTool
	for _, name := range profile.Tools {
		t, ok := r.tools[name]
		if !ok {
			continue
		}
		if name == webSearchTool {
			if _, err := r.auth.LocalDatasetTarget(ctx, authorization.Target{SourceID: t.target.Source, DatasetID: t.target.Dataset}); err != nil {
				continue
			}
		}
		for _, scope := range profile.Datasets {
			if t.target != (DatasetBinding{}) && scope != t.target {
				continue
			}
			if r.auth.AgentToolAllowed(ctx, profile.ID, name, scope.Source, scope.Dataset) {
				tools = append(tools, t)
				break
			}
		}
	}
	return tools, nil
}

func (t registeredTool) Name() string                    { return t.name }
func (t registeredTool) Description() string             { return t.description }
func (t registeredTool) ApprovalRequired() bool          { return t.requiresApproval }
func (t registeredTool) InputSchema() string             { return string(t.schema) }
func (t registeredTool) RequiredDataset() DatasetBinding { return t.target }

func (r *Runtime) Approval(ctx context.Context, id string) (Approval, error) {
	owner, run, err := r.waitingRun(ctx, id)
	if err != nil {
		return Approval{}, err
	}
	return r.center.registry.Approval(ctx, owner, run)
}

func (r *Runtime) Review(ctx context.Context, id, approvalID, digest string, approve bool) (Approval, error) {
	owner, run, err := r.waitingRun(ctx, id)
	if err != nil {
		return Approval{}, err
	}
	if !validID(approvalID) || len(digest) != 64 {
		return Approval{}, invalidRuntime("approval ID and digest are required")
	}
	result, err := r.center.registry.ReviewRun(ctx, owner, run, approvalID, digest, approve)
	if err == nil {
		r.center.audit.LogAuditEvent(ctx, "review", "ai_approval", result.ID, "", result.Status)
	}
	return result, err
}

func (r *Runtime) Resume(ctx context.Context, id, approval string) (Prepared, error) {
	owner, run, err := r.waitingRun(ctx, id)
	if err != nil {
		return Prepared{}, err
	}
	if !validID(approval) || approval != run.ApprovalID {
		return Prepared{}, runtimeDenied()
	}
	current, checkpoint, err := r.center.registry.ResumeRun(ctx, owner, run, approval)
	if err != nil {
		return Prepared{}, err
	}
	r.center.audit.LogAuditEvent(ctx, "consume", "ai_approval", approval, "", "consumed")
	return Prepared{run: current, owner: owner, checkpoint: &checkpoint}, nil
}

func (r *Runtime) waitingRun(ctx context.Context, id string) (int64, Run, error) {
	if !r.limits.enabled || r.center.registry == nil {
		return 0, Run{}, runtimeDenied()
	}
	if err := r.auth.RequireUserOperation(ctx, ApproveOperation); err != nil {
		return 0, Run{}, err
	}
	owner, err := r.center.owner(ctx)
	if err != nil {
		return 0, Run{}, err
	}
	run, err := r.center.Run(ctx, id)
	if err != nil {
		return 0, Run{}, err
	}
	auth, _ := biz.AuthFromContext(ctx)
	profile, err := r.center.activeProfile(ctx, run.AgentID)
	if err != nil || profile.Revision != run.AgentRevision || run.Status != WaitingApproval || auth == nil ||
		run.SessionHash != auth.CredentialHash {
		return 0, Run{}, runtimeDenied()
	}
	return owner, run, nil
}

func (r *Runtime) ToolExecutions(ctx context.Context, id string) ([]ToolExecution, error) {
	owner, err := r.center.owner(ctx)
	if err != nil {
		return nil, err
	}
	run, err := r.center.Run(ctx, id)
	if err != nil {
		return nil, err
	}
	if run.AgentID == "" || r.center.registry == nil {
		return nil, nil
	}
	return r.center.registry.ToolExecutions(ctx, owner, id)
}

func (r *Runtime) ReadProofs(ctx context.Context, message Message) bool {
	if len(message.Proofs) == 0 {
		return true
	}
	run, err := r.center.Run(ctx, message.RunID)
	if err != nil || r.auth.RequireUserOperation(ctx, authorization.ToolOperation) != nil {
		return false
	}
	profile, err := r.center.activeProfile(ctx, run.AgentID)
	if err != nil || profile.Revision != run.AgentRevision {
		return false
	}
	for _, proof := range message.Proofs {
		if !slices.Contains(profile.Tools, proof.Tool) || !slices.Contains(profile.Datasets, DatasetBinding{proof.Target.SourceID, proof.Target.DatasetID}) {
			return false
		}
		decision, err := r.auth.Check(ctx, proof.Target)
		if err != nil || !decision.Allowed || decision.Epoch != proof.Target.Epoch {
			return false
		}
	}
	return true
}

func (r *Runtime) recheck(ctx context.Context, run Run, proofs []Proof) error {
	if _, err := r.auth.BindRun(ctx, run.ID); err != nil {
		return err
	}
	if err := r.auth.RequireUserOperation(ctx, modelcenter.UseOperation); err != nil {
		return err
	}
	model, err := r.center.models.ResolveChat(ctx, run.ModelID)
	if err != nil || model.Version != run.ModelVersion {
		return runtimeDenied()
	}
	for _, proof := range proofs {
		if err := r.gateway.Recheck(ctx, proof.Tool, proof.Target); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) approvalDigest(run Run, tool registeredTool, request authorization.ToolRequest) string {
	return canonicalDigest([]any{run.ID, run.AgentID, run.AgentRevision, run.ModelID, run.ModelVersion,
		tool.name, tool.fingerprint, request.Target, sha256Hex(request.Params)})
}

func (r *Runtime) pause(ctx context.Context, owner int64, run Run, state *Checkpoint, tool registeredTool,
	request authorization.ToolRequest, call modelcenter.ToolCall) (Approval, error) {
	if err := r.auth.RequireUserOperation(ctx, ApproveOperation); err != nil {
		return Approval{}, err
	}
	if err := r.recheck(ctx, run, state.Proofs); err != nil {
		return Approval{}, err
	}
	now := time.Now()
	credential, _ := biz.AuthFromContext(ctx)
	expires := minTimeValue(now.Add(r.limits.approvalTTL), minTimeValue(run.DeadlineAt, credential.CredentialExpiresAt))
	digest := r.approvalDigest(run, tool, request)
	call.Function.Arguments = string(request.Params)
	state.Call = &call
	state.ApprovalExpiry = expires
	state.Execution = ToolExecution{ID: uuid.NewString(), RunID: run.ID, Tool: tool.name, Digest: digest, Status: "waiting_approval", CreatedAt: now}
	approval := Approval{ID: uuid.NewString(), RunID: run.ID, Tool: tool.name, Digest: digest, Intent: string(request.Params),
		OwnerID: owner, ExpiresAt: expires, Status: "pending"}
	return approval, r.center.registry.PauseRun(ctx, owner, run, approval, *state)
}

func (r *Runtime) RegisteredTools(ctx context.Context) ([]registeredTool, error) {
	if err := r.profileAccess(ctx, false); err != nil {
		return nil, err
	}
	tools := make([]registeredTool, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, tool)
	}
	slices.SortFunc(tools, func(a, b registeredTool) int { return strings.Compare(a.name, b.name) })
	return tools, nil
}

func (r *Runtime) UsageStatus(ctx context.Context) (UsageStatus, error) {
	if !r.limits.enabled || r.center.registry == nil {
		return UsageStatus{}, runtimeDenied()
	}
	if err := r.auth.RequireUserOperation(ctx, string(authorization.RunAgent)); err != nil {
		return UsageStatus{}, err
	}
	owner, err := r.center.owner(ctx)
	if err != nil {
		return UsageStatus{}, err
	}
	status, err := r.center.registry.UsageStatus(ctx, owner)
	if status.DailyLimit == 0 {
		status.DailyLimit = r.limits.dailyTokens
	}
	status.ConcurrentLimit = r.limits.concurrent
	return status, err
}
