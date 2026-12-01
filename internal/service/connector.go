package service

import (
	"context"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type ConnectorService struct {
	v1.UnimplementedConnectorServiceServer
	live *LiveAI
}

func NewConnectorService(live *LiveAI) *ConnectorService {
	return &ConnectorService{live: live}
}

func (s *ConnectorService) ListConnectors(ctx context.Context, _ *emptypb.Empty) (*v1.ListConnectorsReply, error) {
	items, err := s.live.Runtime(ctx).Connectors.List(ctx)
	if err != nil {
		return nil, err
	}
	result := &v1.ListConnectorsReply{}
	for _, item := range items {
		status := &v1.ConnectorStatus{Id: item.ID, Kind: item.Kind, SourceId: item.Source, DatasetId: item.Dataset,
			Sequence: item.Sequence, ErrorCode: item.ErrorCode, Syncing: item.LeaseUntil.After(time.Now()),
			Capabilities: &v1.ConnectorCapabilities{Incremental: item.Capabilities.Incremental,
				LiveAuthorization: item.Capabilities.LiveAuthorization, UserDelegation: item.Capabilities.UserDelegation,
				NativeContent: item.Capabilities.NativeContent}}
		if !item.LastSuccess.IsZero() {
			status.LastSuccessAt = timestamppb.New(item.LastSuccess)
		}
		if !item.NextPoll.IsZero() {
			status.NextPollAt = timestamppb.New(item.NextPoll)
		}
		result.Connectors = append(result.Connectors, status)
	}
	return result, nil
}

func (s *ConnectorService) TriggerConnectorSync(ctx context.Context, request *v1.TriggerConnectorSyncRequest) (*emptypb.Empty, error) {
	if err := s.live.Runtime(ctx).Connectors.Trigger(ctx, request.GetId()); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s *ConnectorService) ReceiveWebhook(ctx context.Context, id, timestamp, signature string, body []byte) error {
	return s.live.Runtime(ctx).Connectors.Receive(ctx, id, timestamp, signature, body)
}
