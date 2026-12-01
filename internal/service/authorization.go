package service

import (
	"context"
	"encoding/json"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type AuthorizationService struct {
	v1.UnimplementedAuthorizationServiceServer
	live *LiveAI
}

func NewAuthorizationService(live *LiveAI) *AuthorizationService {
	return &AuthorizationService{live: live}
}

func (s *AuthorizationService) CheckPermission(ctx context.Context, req *v1.CheckPermissionRequest) (*v1.PermissionDecision, error) {
	if req.GetTarget() == nil {
		return nil, v1.ErrorInvalidPayload("authorization target required")
	}
	decision, err := s.live.Runtime(ctx).Authorization.Check(ctx, toAuthorizationTarget(req.GetTarget()))
	if err != nil {
		return nil, err
	}
	return fromDecision(decision), nil
}

func (s *AuthorizationService) BatchCheckPermissions(ctx context.Context, req *v1.BatchCheckPermissionsRequest) (*v1.BatchCheckPermissionsReply, error) {
	input := make([]authorization.Target, 0, len(req.GetTargets()))
	for _, target := range req.GetTargets() {
		input = append(input, toAuthorizationTarget(target))
	}
	decisions, err := s.live.Runtime(ctx).Authorization.Batch(ctx, input)
	if err != nil {
		return nil, err
	}
	reply := &v1.BatchCheckPermissionsReply{Decisions: make([]*v1.PermissionDecision, 0, len(decisions))}
	for _, decision := range decisions {
		reply.Decisions = append(reply.Decisions, fromDecision(decision))
	}
	return reply, nil
}

func (s *AuthorizationService) GetDatasetScope(ctx context.Context, req *v1.GetDatasetScopeRequest) (*v1.GetDatasetScopeReply, error) {
	ids, epoch, err := s.live.Runtime(ctx).Authorization.DatasetScope(ctx, req.GetSourceId(), req.GetDatasetIds())
	if err != nil {
		return nil, err
	}
	return &v1.GetDatasetScopeReply{DatasetIds: ids, SecurityEpoch: epoch}, nil
}

func (s *AuthorizationService) GetSourcePolicy(ctx context.Context, req *v1.GetSourcePolicyRequest) (*v1.SourcePolicy, error) {
	policy, err := s.live.Runtime(ctx).Authorization.GetSource(ctx, req.GetSourceId())
	if err != nil {
		return nil, err
	}
	return fromSourcePolicy(policy)
}

func (s *AuthorizationService) PutSourcePolicy(ctx context.Context, req *v1.PutSourcePolicyRequest) (*v1.SourcePolicy, error) {
	if req.GetPolicy() == nil {
		return nil, v1.ErrorInvalidPayload("source policy required")
	}
	var payload authorization.Source
	wire, err := json.Marshal(req.GetPolicy())
	if err != nil || json.Unmarshal(wire, &payload) != nil {
		return nil, v1.ErrorInvalidSourcePolicy("invalid authorization source policy")
	}
	policy, err := s.live.Runtime(ctx).Authorization.PutSource(ctx, req.GetSourceId(), req.GetEpoch(), payload)
	if err != nil {
		return nil, err
	}
	return fromSourcePolicy(policy)
}

func (s *AuthorizationService) SubmitIdentity(ctx context.Context, req *v1.SubmitIdentityRequest) (*v1.IdentityStatus, error) {
	binding, epoch, err := s.live.Runtime(ctx).Authorization.Submit(ctx, authorization.Binding{
		SourceID: req.GetSourceId(), UserID: req.GetUserId(), Version: req.GetVersion(),
		Subject: req.GetSubject(), Groups: req.GetGroups(), EvidenceRef: req.GetEvidenceRef(),
	})
	if err != nil {
		return nil, err
	}
	return fromBinding(binding, epoch), nil
}

func (s *AuthorizationService) GetIdentity(ctx context.Context, req *v1.GetIdentityRequest) (*v1.IdentityReview, error) {
	binding, epoch, err := s.live.Runtime(ctx).Authorization.GetIdentity(ctx, req.GetSourceId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	return &v1.IdentityReview{
		Identity: fromBinding(binding, epoch), Subject: binding.Subject, Groups: binding.Groups,
		EvidenceRef: binding.EvidenceRef, SubmittedBy: binding.SubmittedBy, ReviewedBy: binding.ReviewedBy,
	}, nil
}

func (s *AuthorizationService) ReviewIdentity(ctx context.Context, req *v1.ReviewIdentityRequest) (*v1.IdentityStatus, error) {
	binding, epoch, err := s.live.Runtime(ctx).Authorization.Review(ctx, req.GetSourceId(), req.GetUserId(), req.GetVersion(), req.GetDecision())
	if err != nil {
		return nil, err
	}
	return fromBinding(binding, epoch), nil
}

func (s *AuthorizationService) RequestBodyLimit() int64 {
	return s.live.Runtime(context.Background()).Authorization.RequestBodyLimit()
}

func fromSourcePolicy(policy authorization.Source) (*v1.SourcePolicy, error) {
	var result v1.SourcePolicy
	encoded, err := json.Marshal(policy)
	if err != nil || json.Unmarshal(encoded, &result) != nil {
		return nil, v1.ErrorAuthorizationUnavailable("authorization policy unavailable")
	}
	return &result, nil
}

func toAuthorizationTarget(target *v1.PermissionTarget) authorization.Target {
	return authorization.Target{
		SourceID: target.GetSourceId(), DatasetID: target.GetDatasetId(), ResourceID: target.GetResourceId(),
		Action: target.GetAction(), ContentVersion: target.GetContentVersion(), ACLVersion: target.GetAclVersion(),
		Epoch: target.GetSecurityEpoch(),
	}
}

func fromDecision(decision authorization.Decision) *v1.PermissionDecision {
	return &v1.PermissionDecision{
		Allowed: decision.Allowed, SecurityEpoch: decision.Epoch, PermissionSetId: decision.PermissionSetID,
	}
}

func fromBinding(binding authorization.Binding, epoch int32) *v1.IdentityStatus {
	status := &v1.IdentityStatus{
		SourceId: binding.SourceID, UserId: binding.UserID, Version: binding.Version,
		Status: binding.Status, SecurityEpoch: epoch,
	}
	if !binding.VerifiedUntil.IsZero() {
		status.VerifiedUntil = timestamppb.New(binding.VerifiedUntil)
	}
	return status
}

func (s *AuthorizationService) ListSourcePolicies(ctx context.Context, req *v1.ListSourcePoliciesRequest) (*v1.ListSourcePoliciesReply, error) {
	ids, next, err := s.live.Runtime(ctx).Authorization.ListSourcePolicies(ctx, req.GetAfterId())
	if err != nil {
		return nil, err
	}
	return &v1.ListSourcePoliciesReply{SourceIds: ids, NextAfterId: next}, nil
}
