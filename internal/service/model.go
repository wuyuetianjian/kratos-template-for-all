package service

import (
	"context"
	"encoding/json"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
	"go.einride.tech/aip/fieldmask"
	"google.golang.org/protobuf/types/known/emptypb"
)

type ModelService struct {
	v1.UnimplementedModelCenterServiceServer
	live  *LiveAI
	audit *biz.UseCase
}

func NewModelService(live *LiveAI, audit *biz.UseCase) *ModelService {
	return &ModelService{live: live, audit: audit}
}

func (s *ModelService) ListModels(ctx context.Context, req *v1.ListModelsRequest) (*v1.ListModelsReply, error) {
	models, next, err := s.live.Runtime(ctx).Models.List(ctx, modelcenter.Kind(req.GetKind()), req.GetAfterId(), req.GetPageSize())
	if err != nil {
		return nil, err
	}
	reply := &v1.ListModelsReply{Models: make([]*v1.Model, 0, len(models)), NextAfterId: next}
	for _, model := range models {
		reply.Models = append(reply.Models, toModel(model))
	}
	return reply, nil
}

func (s *ModelService) GetModel(ctx context.Context, req *v1.GetModelRequest) (*v1.Model, error) {
	model, err := s.live.Runtime(ctx).Models.Get(ctx, req.GetId())
	return toModel(model), err
}

func (s *ModelService) CreateModel(ctx context.Context, req *v1.CreateModelRequest) (*v1.Model, error) {
	model, err := s.live.Runtime(ctx).Models.Create(ctx, toDefinition(req.GetDefinition()), req.GetApiKey(), req.GetValidateOnly())
	if !req.GetValidateOnly() {
		s.record(ctx, "create", model.ID, err)
	}
	return toModel(model), err
}

func (s *ModelService) UpdateModel(ctx context.Context, req *v1.UpdateModelRequest) (*v1.Model, error) {
	input := req.GetDefinition()
	mask := req.GetUpdateMask()
	if input == nil || (len(mask.GetPaths()) > 0 && !fieldmask.IsFullReplacement(mask) && !mask.IsValid(input)) {
		return nil, v1.ErrorInvalidPayload("invalid model definition or update mask")
	}
	model, err := s.live.Runtime(ctx).Models.Update(ctx, req.GetId(), req.GetVersion(), func(existing modelcenter.Definition) modelcenter.Definition {
		next := fromDefinition(existing)
		fieldmask.Update(mask, next, input)
		return toDefinition(next)
	}, req.ApiKey, req.GetValidateOnly())
	if !req.GetValidateOnly() {
		s.record(ctx, "update", req.GetId(), err)
	}
	return toModel(model), err
}

func (s *ModelService) DeleteModel(ctx context.Context, req *v1.DeleteModelRequest) (*emptypb.Empty, error) {
	err := s.live.Runtime(ctx).Models.Delete(ctx, req.GetId(), req.GetVersion())
	s.record(ctx, "delete", req.GetId(), err)
	return &emptypb.Empty{}, err
}

func (s *ModelService) RotateModelKey(ctx context.Context, req *v1.RotateModelKeyRequest) (*v1.Model, error) {
	model, err := s.live.Runtime(ctx).Models.Rotate(ctx, req.GetId(), req.GetVersion(), req.GetApiKey(), req.GetValidateOnly())
	if !req.GetValidateOnly() {
		s.record(ctx, "rotate_key", req.GetId(), err)
	}
	return toModel(model), err
}

func (s *ModelService) SetModelApproval(ctx context.Context, req *v1.SetModelApprovalRequest) (*v1.Model, error) {
	if len(req.GetDataClasses()) > 4 {
		return nil, v1.ErrorInvalidPayload("invalid data classes")
	}
	classes := make([]modelcenter.Classification, 0, len(req.GetDataClasses()))
	for _, class := range req.GetDataClasses() {
		classes = append(classes, modelcenter.Classification(class))
	}
	model, err := s.live.Runtime(ctx).Models.Approve(ctx, req.GetId(), req.GetVersion(), classes)
	s.record(ctx, "set_approval", req.GetId(), err, model)
	return toModel(model), err
}

func (s *ModelService) SetDefaultModel(ctx context.Context, req *v1.SetDefaultModelRequest) (*v1.Model, error) {
	model, err := s.live.Runtime(ctx).Models.SetDefault(ctx, req.GetId(), req.GetVersion(), req.GetEnabled())
	s.record(ctx, "set_default", req.GetId(), err)
	return toModel(model), err
}

func (s *ModelService) CheckModel(ctx context.Context, req *v1.CheckModelRequest) (*v1.CheckModelReply, error) {
	result, err := s.live.Runtime(ctx).Models.Check(ctx, req.GetId(), req.GetVersion(), req.GetCapability())
	s.record(ctx, "check_capability", req.GetId(), err)
	if err != nil {
		return nil, err
	}
	return &v1.CheckModelReply{Capability: req.GetCapability(), Supported: result.Supported, Dimensions: result.Dimensions}, nil
}

func (s *ModelService) record(ctx context.Context, action, id string, err error, approval ...modelcenter.Model) {
	// Failed request fields may contain arbitrary input. Record only known IDs.
	if err != nil {
		id = ""
	}
	if auth, ok := biz.AuthFromContext(ctx); !ok || auth == nil || auth.IsServiceAccount {
		return
	}
	outcome := "success"
	if err != nil {
		outcome = "rejected"
	} else if len(approval) == 1 {
		detail, _ := json.Marshal(struct {
			Version int32                        `json:"version"`
			Classes []modelcenter.Classification `json:"approved_classes"`
		}{approval[0].Version, approval[0].ApprovedClasses})
		outcome = string(detail)
	}
	ip, _ := requestMeta(ctx)
	s.audit.LogAuditEvent(ctx, action, "ai_model", id, ip, outcome)
}

func toDefinition(model *v1.ModelDefinition) modelcenter.Definition {
	if model == nil {
		return modelcenter.Definition{}
	}
	return modelcenter.Definition{
		Name: model.GetName(), Kind: modelcenter.Kind(model.GetKind()), Provider: model.GetProvider(),
		BaseURL: model.GetBaseUrl(), ModelID: model.GetModelId(), Enabled: model.GetEnabled(),
		TimeoutSeconds: model.GetTimeoutSeconds(), Temperature: model.Temperature,
		MaxTokens: model.GetMaxTokens(), Dimensions: model.GetDimensions(), ReportStreamUsage: model.GetReportStreamUsage(),
	}
}

func toModel(model modelcenter.Model) *v1.Model {
	d := model.Definition
	classes := make([]string, 0, len(model.ApprovedClasses))
	for _, class := range model.ApprovedClasses {
		classes = append(classes, string(class))
	}
	return &v1.Model{
		Id: model.ID, Version: model.Version, HasApiKey: model.HasAPIKey,
		ApprovedClasses: classes, IsDefault: model.IsDefault,
		EndpointZone: model.EndpointZone, DeploymentRegion: model.DeploymentRegion, RetentionPolicy: model.RetentionPolicy,
		Definition: fromDefinition(d),
	}
}

func fromDefinition(d modelcenter.Definition) *v1.ModelDefinition {
	return &v1.ModelDefinition{
		Name: d.Name, Kind: string(d.Kind), Provider: d.Provider, BaseUrl: d.BaseURL,
		ModelId: d.ModelID, Enabled: &d.Enabled, TimeoutSeconds: d.TimeoutSeconds,
		Temperature: d.Temperature, MaxTokens: d.MaxTokens, Dimensions: d.Dimensions, ReportStreamUsage: d.ReportStreamUsage,
	}
}
