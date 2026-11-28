package service

import (
	"context"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (s *IncidentService) ListDepartmentGrants(ctx context.Context, req *v1.ListDepartmentGrantsRequest) (*v1.ListDepartmentGrantsReply, error) {
	grants, err := s.useCase.ListDepartmentGrants(ctx, req.GetOrganizationUnitId())
	if err != nil {
		return nil, err
	}
	result := make([]*v1.DepartmentGrant, 0, len(grants))
	for _, grant := range grants {
		result = append(result, &v1.DepartmentGrant{
			RoleId: grant.RoleID, RoleName: grant.RoleName, IncludeDescendants: grant.IncludeDescendants,
		})
	}
	return &v1.ListDepartmentGrantsReply{Grants: result}, nil
}

func (s *IncidentService) SetDepartmentGrant(ctx context.Context, req *v1.SetDepartmentGrantRequest) (*emptypb.Empty, error) {
	if err := s.useCase.SetDepartmentGrant(ctx, req.GetOrganizationUnitId(), req.GetRoleId(), req.GetIncludeDescendants()); err != nil {
		return nil, err
	}
	ip, _ := requestMeta(ctx)
	s.useCase.LogAuditEvent(ctx, "set-department-role", "organization", resourceID(req.GetOrganizationUnitId()), ip,
		auditFieldsDetail("设置部门角色", map[string]any{"role_id": req.GetRoleId(), "include_descendants": req.GetIncludeDescendants()}))
	return &emptypb.Empty{}, nil
}

func (s *IncidentService) DeleteDepartmentGrant(ctx context.Context, req *v1.DeleteDepartmentGrantRequest) (*emptypb.Empty, error) {
	if err := s.useCase.DeleteDepartmentGrant(ctx, req.GetOrganizationUnitId(), req.GetRoleId()); err != nil {
		return nil, err
	}
	ip, _ := requestMeta(ctx)
	s.useCase.LogAuditEvent(ctx, "revoke-department-role", "organization", resourceID(req.GetOrganizationUnitId()), ip,
		auditFieldsDetail("撤销部门角色", map[string]any{"role_id": req.GetRoleId()}))
	return &emptypb.Empty{}, nil
}

func (s *IncidentService) signedInUser(ctx context.Context, user *biz.User) (*v1.User, error) {
	result := convertUser(user)
	operations, err := s.useCase.DepartmentOperations(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	result.DepartmentOperations = operations
	settings, err := s.useCase.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	result.OrganizationExternalManaged = settings.IsOrganizationExternalManaged()
	return result, nil
}
