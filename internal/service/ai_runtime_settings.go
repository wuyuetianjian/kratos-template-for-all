package service

import (
	"context"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	knowledgev1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiconfig"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/structpb"
)

type AIRuntimeSettingsService struct {
	v1.UnimplementedAIRuntimeSettingsServiceServer
	center *aiconfig.Center
	live   *LiveAI
	auth   *biz.UseCase
}

func NewAIRuntimeSettingsService(center *aiconfig.Center, live *LiveAI, auth *biz.UseCase) *AIRuntimeSettingsService {
	return &AIRuntimeSettingsService{center: center, live: live, auth: auth}
}

func (s *AIRuntimeSettingsService) GetAIRuntimeSettings(ctx context.Context, _ *emptypb.Empty) (*v1.AIRuntimeSettings, error) {
	config, credentials, restart, err := s.center.View(ctx)
	if err != nil {
		return nil, err
	}
	data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(config)
	settings := &structpb.Struct{}
	if err != nil || protojson.Unmarshal(data, settings) != nil {
		return nil, v1.ErrorAuthorizationUnavailable("stored AI settings are invalid")
	}
	return &v1.AIRuntimeSettings{Settings: settings, ConfiguredCredentials: credentials, RestartRequired: restart}, nil
}

func (s *AIRuntimeSettingsService) UpdateAIRuntimeSettings(ctx context.Context, req *v1.UpdateAIRuntimeSettingsRequest) (*v1.AIRuntimeSettings, error) {
	if req.GetSettings() == nil {
		return nil, v1.ErrorInvalidPayload("AI settings are required")
	}
	data, err := protojson.Marshal(req.GetSettings())
	if err != nil {
		return nil, v1.ErrorInvalidPayload("invalid AI settings")
	}
	if err := s.center.Update(ctx, data, req.GetCredentials(), s.validateReferences, s.verifyConnectorAccounts, req.GetValidateOnly()); err != nil {
		return nil, err
	}
	if req.GetValidateOnly() {
		return &v1.AIRuntimeSettings{}, nil
	}
	return s.GetAIRuntimeSettings(ctx, nil)
}

func (s *AIRuntimeSettingsService) validateReferences(ctx context.Context, config *conf.AI) error {
	runtime := s.live.Runtime(ctx)
	if err := runtime.Models.ValidateRetrievalModels(ctx, config); err != nil {
		return err
	}
	web := config.GetWebSearch()
	if web.GetEnabled() {
		target := authorization.Target{SourceID: web.GetSourceId(), DatasetID: web.GetDatasetId()}
		if _, err := runtime.Authorization.LocalDatasetTarget(ctx, target); err != nil {
			return v1.ErrorInvalidPayload("web_search: enable local source %q and dataset %q in Source Policies", target.SourceID, target.DatasetID)
		}
	}
	return nil
}

func (s *AIRuntimeSettingsService) verifyConnectorAccounts(ctx context.Context, cfg *conf.ConnectorSettings_Connector) error {
	content, err := s.auth.AuthorizeServiceAccount(ctx, cfg.GetContentAccountToken(), knowledgev1.OperationKnowledgeGatewayServiceIngest)
	if err != nil {
		return err
	}
	acl, err := s.auth.AuthorizeServiceAccount(ctx, cfg.GetAclAccountToken(), knowledgev1.OperationKnowledgeGatewayServiceReplaceACL)
	if err != nil {
		return err
	}
	if content.UserID == acl.UserID {
		return v1.ErrorInvalidPayload("content and ACL accounts must be distinct")
	}
	return nil
}
