package service

import (
	"context"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type AgentRegistryService struct {
	v1.UnimplementedAgentRegistryServiceServer
	live *LiveAI
}

func NewAgentRegistryService(live *LiveAI) *AgentRegistryService {
	return &AgentRegistryService{live: live}
}

func (s *AgentRegistryService) ListAgents(ctx context.Context, req *v1.ListAgentsRequest) (*v1.ListAgentsReply, error) {
	return s.list(ctx, req, false)
}
func (s *AgentRegistryService) ListAvailableAgents(ctx context.Context, req *v1.ListAgentsRequest) (*v1.ListAgentsReply, error) {
	return s.list(ctx, req, true)
}
func (s *AgentRegistryService) list(ctx context.Context, req *v1.ListAgentsRequest, available bool) (*v1.ListAgentsReply, error) {
	profiles, next, err := s.live.Runtime(ctx).Agent.Profiles(ctx, req.GetAfterId(), req.GetPageSize(), available)
	if err != nil {
		return nil, err
	}
	out := &v1.ListAgentsReply{NextAfterId: next}
	for _, profile := range profiles {
		out.Agents = append(out.Agents, agentProfile(profile))
	}
	return out, nil
}
func (s *AgentRegistryService) GetAgent(ctx context.Context, req *v1.GetAgentRequest) (*v1.AgentProfile, error) {
	profile, err := s.live.Runtime(ctx).Agent.Profile(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	return agentProfile(profile), nil
}
func (s *AgentRegistryService) CreateAgent(ctx context.Context, req *v1.SaveAgentRequest) (*v1.AgentProfile, error) {
	if req.GetId() != "" || req.GetRevision() != 0 {
		return nil, v1.ErrorInvalidPayload("new Agent cannot specify ID or revision")
	}
	return s.save(ctx, req)
}
func (s *AgentRegistryService) UpdateAgent(ctx context.Context, req *v1.SaveAgentRequest) (*v1.AgentProfile, error) {
	if req.GetId() == "" {
		return nil, v1.ErrorInvalidPayload("Agent ID required")
	}
	return s.save(ctx, req)
}
func (s *AgentRegistryService) save(ctx context.Context, req *v1.SaveAgentRequest) (*v1.AgentProfile, error) {
	in := req.GetProfile()
	if in == nil {
		return nil, v1.ErrorInvalidPayload("Agent profile required")
	}
	profile := agent.Profile{ID: req.GetId(), Name: in.GetName(), Prompt: in.GetSystemPrompt(), ModelID: in.GetModelId(),
		Enabled: in.GetEnabled(), MaxSteps: int(in.GetMaxSteps()), Tools: in.GetTools()}
	for _, scope := range in.GetDatasets() {
		profile.Datasets = append(profile.Datasets, agent.DatasetBinding{Source: scope.GetSourceId(), Dataset: scope.GetDatasetId()})
	}
	result, err := s.live.Runtime(ctx).Agent.SaveProfile(ctx, profile, req.GetRevision())
	if err != nil {
		return nil, err
	}
	return agentProfile(result), nil
}
func (s *AgentRegistryService) DeleteAgent(ctx context.Context, req *v1.DeleteAgentRequest) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, s.live.Runtime(ctx).Agent.DisableProfile(ctx, req.GetId(), req.GetRevision())
}
func (s *AgentRegistryService) ListTools(ctx context.Context, req *v1.ListToolsRequest) (*v1.ListToolsReply, error) {
	tools, err := s.live.Runtime(ctx).Agent.AvailableTools(ctx, req.GetAgentId())
	if err != nil {
		return nil, err
	}
	result := &v1.ListToolsReply{}
	for _, tool := range tools {
		result.Tools = append(result.Tools, &v1.ToolInfo{Name: tool.Name(), Description: tool.Description(), ApprovalRequired: tool.ApprovalRequired(), InputSchema: tool.InputSchema()})
	}
	return result, nil
}
func (s *AgentRegistryService) ListRegisteredTools(ctx context.Context, _ *emptypb.Empty) (*v1.ListToolsReply, error) {
	tools, err := s.live.Runtime(ctx).Agent.RegisteredTools(ctx)
	if err != nil {
		return nil, err
	}
	result := &v1.ListToolsReply{}
	for _, tool := range tools {
		info := &v1.ToolInfo{Name: tool.Name(), Description: tool.Description(), ApprovalRequired: tool.ApprovalRequired(), InputSchema: tool.InputSchema()}
		if target := tool.RequiredDataset(); target != (agent.DatasetBinding{}) {
			info.RequiredDataset = &v1.DatasetBinding{SourceId: target.Source, DatasetId: target.Dataset}
		}
		result.Tools = append(result.Tools, info)
	}
	return result, nil
}
func (s *AgentRegistryService) GetRunApproval(ctx context.Context, req *v1.GetRunApprovalRequest) (*v1.RunApproval, error) {
	approval, err := s.live.Runtime(ctx).Agent.Approval(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	return toApproval(approval), nil
}
func (s *AgentRegistryService) ApproveRun(ctx context.Context, req *v1.ApproveRunRequest) (*v1.RunApproval, error) {
	approval, err := s.live.Runtime(ctx).Agent.Review(ctx, req.GetId(), req.GetApprovalId(), req.GetDigest(), req.GetApprove())
	if err != nil {
		return nil, err
	}
	return toApproval(approval), nil
}
func (s *AgentRegistryService) ListToolExecutions(ctx context.Context, req *v1.GetRunApprovalRequest) (*v1.ListToolExecutionsReply, error) {
	tools, err := s.live.Runtime(ctx).Agent.ToolExecutions(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	out := &v1.ListToolExecutionsReply{}
	for _, tool := range tools {
		out.Executions = append(out.Executions, toToolExecution(tool))
	}
	return out, nil
}
func agentProfile(p agent.Profile) *v1.AgentProfile {
	result := &v1.AgentProfile{Id: p.ID, Revision: p.Revision, Name: p.Name, SystemPrompt: p.Prompt, ModelId: p.ModelID,
		Enabled: p.Enabled, MaxSteps: uint32(p.MaxSteps), Tools: p.Tools}
	for _, scope := range p.Datasets {
		result.Datasets = append(result.Datasets, &v1.DatasetBinding{SourceId: scope.Source, DatasetId: scope.Dataset})
	}
	return result
}
func toApproval(item agent.Approval) *v1.RunApproval {
	return &v1.RunApproval{Id: item.ID, RunId: item.RunID, Tool: item.Tool, Digest: item.Digest, Intent: item.Intent,
		Status: item.Status, ExpiresAt: timestamppb.New(item.ExpiresAt)}
}
func toToolExecution(item agent.ToolExecution) *v1.ToolExecutionStatus {
	result := &v1.ToolExecutionStatus{Id: item.ID, Tool: item.Tool, Status: item.Status, CreatedAt: timestamppb.New(item.CreatedAt)}
	if !item.FinishedAt.IsZero() {
		result.FinishedAt = timestamppb.New(item.FinishedAt)
	}
	return result
}
func sourceCitations(proofs []agent.Proof) []*v1.SourceCitation {
	var result []*v1.SourceCitation
	seen := make(map[string]bool)
	for _, proof := range proofs {
		if proof.ChunkID == "" || seen[proof.ChunkID] {
			continue
		}
		seen[proof.ChunkID] = true
		t := proof.Target
		result = append(result, &v1.SourceCitation{SourceId: t.SourceID, DatasetId: t.DatasetID, ResourceId: t.ResourceID,
			ChunkId: proof.ChunkID, Title: proof.Title, SourceUrl: proof.URL, ContentVersion: t.ContentVersion, AclVersion: t.ACLVersion})
	}
	return result
}

func (s *AgentRegistryService) GetAgentUsage(ctx context.Context, _ *emptypb.Empty) (*v1.AgentUsage, error) {
	status, err := s.live.Runtime(ctx).Agent.UsageStatus(ctx)
	if err != nil {
		return nil, err
	}
	return &v1.AgentUsage{Day: status.Day, ReservedTokens: status.ReservedTokens, DailyLimit: status.DailyLimit,
		ActiveRuns: int32(status.ActiveRuns), ConcurrencyLimit: int32(status.ConcurrentLimit),
		ReportedInputTokens: status.ReportedInput, ReportedOutputTokens: status.ReportedOutput, ReportedTotalTokens: status.ReportedTotal,
		RunsReportingUsage: status.RunsReportingUsage, FinishedRuns: status.FinishedRuns}, nil
}
