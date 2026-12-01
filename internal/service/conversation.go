package service

import (
	"context"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type ConversationService struct {
	v1.UnimplementedAgentConversationServiceServer
	live *LiveAI
}

func NewConversationService(live *LiveAI) *ConversationService {
	return &ConversationService{live: live}
}

func (s *ConversationService) GetChatStatus(ctx context.Context, _ *emptypb.Empty) (*v1.ChatStatus, error) {
	enabled, maxBytes, err := s.live.Runtime(ctx).Chat.Availability(ctx)
	return &v1.ChatStatus{Enabled: enabled, MessageMaxBytes: maxBytes}, err
}

func (s *ConversationService) ListChatModels(ctx context.Context, _ *emptypb.Empty) (*v1.ListChatModelsReply, error) {
	models, err := s.live.Runtime(ctx).Chat.ChatModels(ctx)
	if err != nil {
		return nil, err
	}
	reply := &v1.ListChatModelsReply{Models: make([]*v1.ChatModelOption, 0, len(models))}
	for _, model := range models {
		reply.Models = append(reply.Models, &v1.ChatModelOption{Id: model.ID, Name: model.Name, IsDefault: model.IsDefault})
	}
	return reply, nil
}

func (s *ConversationService) CreateConversation(ctx context.Context, req *v1.CreateConversationRequest) (*v1.Conversation, error) {
	conversation, err := s.live.Runtime(ctx).Chat.CreateAgentConversation(ctx, req.GetTitle(), req.GetAgentId())
	return toChatConversation(conversation), err
}

func (s *ConversationService) ListConversations(ctx context.Context, req *v1.ListConversationsRequest) (*v1.ListConversationsReply, error) {
	items, next, err := s.live.Runtime(ctx).Chat.Conversations(ctx, req.GetAfterId(), req.GetPageSize())
	if err != nil {
		return nil, err
	}
	reply := &v1.ListConversationsReply{NextAfterId: next, Conversations: make([]*v1.Conversation, 0, len(items))}
	for _, item := range items {
		reply.Conversations = append(reply.Conversations, toChatConversation(item))
	}
	return reply, nil
}

func (s *ConversationService) GetConversation(ctx context.Context, req *v1.GetConversationRequest) (*v1.Conversation, error) {
	conversation, err := s.live.Runtime(ctx).Chat.Conversation(ctx, req.GetId())
	return toChatConversation(conversation), err
}

func (s *ConversationService) DeleteConversation(ctx context.Context, req *v1.DeleteConversationRequest) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, s.live.Runtime(ctx).Chat.Archive(ctx, req.GetId())
}

func (s *ConversationService) ListMessages(ctx context.Context, req *v1.ListMessagesRequest) (*v1.ListMessagesReply, error) {
	runtime := s.live.Runtime(ctx)
	items, next, err := runtime.Chat.Messages(ctx, req.GetId(), req.GetBeforeSequence(), req.GetPageSize())
	if err != nil {
		return nil, err
	}
	reply := &v1.ListMessagesReply{NextBeforeSequence: next, Messages: make([]*v1.ConversationMessage, 0, len(items))}
	for index := len(items) - 1; index >= 0; index-- {
		item := items[index]
		if !runtime.Agent.ReadProofs(ctx, item) {
			continue
		}
		reply.Messages = append(reply.Messages, &v1.ConversationMessage{
			Id: item.ID, RunId: item.RunID, Sequence: item.Sequence, Role: item.Role, Content: item.Content,
			CreatedAt: timestamppb.New(item.CreatedAt), Citations: sourceCitations(item.Proofs),
		})
	}
	return reply, nil
}

func (s *ConversationService) GetRun(ctx context.Context, req *v1.GetRunRequest) (*v1.ConversationRun, error) {
	run, err := s.live.Runtime(ctx).Chat.Run(ctx, req.GetId())
	return toChatRun(run), err
}

func (s *ConversationService) CancelRun(ctx context.Context, req *v1.CancelRunRequest) (*v1.ConversationRun, error) {
	run, err := s.live.Runtime(ctx).Chat.Cancel(ctx, req.GetId())
	return toChatRun(run), err
}

func (s *ConversationService) StreamSettings(ctx context.Context) (int64, time.Duration, error) {
	chat := s.live.Runtime(ctx).Chat
	enabled, _, err := chat.Availability(ctx)
	if err == nil && !enabled {
		err = v1.ErrorChatDisabled("agent chat is disabled")
	}
	return chat.BodyLimit(), chat.Heartbeat(), err
}

func (s *ConversationService) BeginChat(ctx context.Context, req *v1.ChatRequest) (agent.Prepared, error) {
	return s.live.Runtime(ctx).Chat.Begin(ctx, agent.ChatInput{
		ConversationID: req.GetConversationId(), ModelID: req.GetModelId(), Message: req.GetMessage(), PageContext: req.GetPageContext(),
		RequestID: req.GetClientRequestId(),
	})
}

func (s *ConversationService) ResumeChat(ctx context.Context, id string, req *v1.ResumeRunRequest) (agent.Prepared, error) {
	return s.live.Runtime(ctx).Agent.Resume(ctx, id, req.GetApprovalId())
}

type StreamEvent struct {
	Type string
	Data StreamData
}

type StreamData struct {
	RunID     string                  `json:"run_id"`
	MessageID string                  `json:"message_id,omitempty"`
	Delta     string                  `json:"delta,omitempty"`
	Code      string                  `json:"code,omitempty"`
	Status    string                  `json:"status,omitempty"`
	Usage     *v1.TokenUsage          `json:"usage,omitempty"`
	Approval  *v1.RunApproval         `json:"approval,omitempty"`
	Tool      *v1.ToolExecutionStatus `json:"tool,omitempty"`
	Citations []*v1.SourceCitation    `json:"citations,omitempty"`
}

func (s *ConversationService) StreamChat(ctx context.Context, prepared agent.Prepared, emit func(StreamEvent) error) {
	s.live.Runtime(ctx).Agent.Stream(ctx, prepared, func(event agent.Event) error {
		var approval *v1.RunApproval
		var tool *v1.ToolExecutionStatus
		if event.Approval != nil {
			approval = toApproval(*event.Approval)
		}
		if event.Tool != nil {
			tool = toToolExecution(*event.Tool)
		}
		return emit(StreamEvent{
			Type: event.Type,
			Data: StreamData{
				RunID: event.Run.ID, MessageID: event.MessageID, Delta: event.Delta,
				Status: string(event.Run.Status), Code: event.Code, Usage: toTokenUsage(event.Run.Usage), Approval: approval, Tool: tool, Citations: sourceCitations(event.Proofs),
			},
		})
	})
}

func toChatConversation(item agent.Conversation) *v1.Conversation {
	return &v1.Conversation{
		Id: item.ID, Title: item.Title, ModelId: item.ModelID, ActiveRunId: item.ActiveRunID, AgentId: item.AgentID,
		CreatedAt: timestamppb.New(item.CreatedAt), UpdatedAt: timestamppb.New(item.UpdatedAt),
	}
}

func toChatRun(run agent.Run) *v1.ConversationRun {
	result := &v1.ConversationRun{
		Id: run.ID, ConversationId: run.ConversationID, ModelId: run.ModelID, ModelVersion: run.ModelVersion, AgentId: run.AgentID, ApprovalId: run.ApprovalID,
		Status: string(run.Status), ErrorCode: run.ErrorCode, StartedAt: timestamppb.New(run.StartedAt), Usage: toTokenUsage(run.Usage),
	}
	if !run.FinishedAt.IsZero() {
		result.FinishedAt = timestamppb.New(run.FinishedAt)
	}
	return result
}

func toTokenUsage(tokens *modelcenter.TokenUsage) *v1.TokenUsage {
	if tokens == nil {
		return nil
	}
	return &v1.TokenUsage{InputTokens: tokens.Input, OutputTokens: tokens.Output, TotalTokens: tokens.Total}
}
