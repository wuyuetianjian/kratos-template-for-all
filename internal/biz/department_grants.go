package biz

import (
	"context"
	"slices"

	"github.com/go-kratos/kratos/v3/errors"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
)

type DepartmentGrant struct {
	RoleID             int64
	RoleName           string
	IncludeDescendants bool
}

var departmentScopedOperations = []string{
	v1.OperationTemperateServiceListUsers,
	v1.OperationTemperateServiceGetUser,
	v1.OperationTemperateServiceListOrganizationUnits,
	v1.OperationTemperateServiceListOrganizationTree,
	v1.OperationTemperateServiceGetOrganizationUnit,
}

func IsDepartmentScopedOperation(operation string) bool {
	return slices.Contains(departmentScopedOperations, operation)
}

func (uc *UseCase) DepartmentOperations(ctx context.Context, userID int64) ([]string, error) {
	var result []string
	for _, operation := range departmentScopedOperations {
		ids, err := uc.authRepo.DepartmentOrganizationIDs(ctx, userID, operation)
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			result = append(result, operation)
		}
	}
	return result, nil
}

func (uc *UseCase) requireDepartmentGrantPermission(ctx context.Context, operation string) error {
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return ErrUnauthorized()
	}
	if auth.IsServiceAccount {
		if hasPermission(auth.Roles, auth.Permissions, operation) {
			return nil
		}
		return errors.Forbidden(reasonForbidden, "permission denied")
	}
	_, global, err := uc.authRepo.AccessibleOrganizationIDs(ctx, auth.UserID, operation)
	if err != nil {
		return err
	}
	if !global {
		return errors.Forbidden(reasonForbidden, "permission denied")
	}
	return nil
}

func (uc *UseCase) ListDepartmentGrants(ctx context.Context, orgID int64) ([]DepartmentGrant, error) {
	if err := uc.requireDepartmentGrantPermission(ctx, v1.OperationTemperateServiceListDepartmentGrants); err != nil {
		return nil, err
	}
	if orgID <= 0 {
		return nil, errors.BadRequest(reasonInvalidArgument, "organization is required")
	}
	return uc.authRepo.ListDepartmentGrants(ctx, orgID)
}

func (uc *UseCase) SetDepartmentGrant(ctx context.Context, orgID, roleID int64, descendants bool) error {
	if err := uc.requireDepartmentGrantPermission(ctx, v1.OperationTemperateServiceSetDepartmentGrant); err != nil {
		return err
	}
	if orgID <= 0 || roleID <= 0 {
		return errors.BadRequest(reasonInvalidArgument, "organization and role are required")
	}
	return uc.authRepo.SetDepartmentGrant(ctx, orgID, roleID, descendants)
}

func (uc *UseCase) DeleteDepartmentGrant(ctx context.Context, orgID, roleID int64) error {
	if err := uc.requireDepartmentGrantPermission(ctx, v1.OperationTemperateServiceDeleteDepartmentGrant); err != nil {
		return err
	}
	if orgID <= 0 || roleID <= 0 {
		return errors.BadRequest(reasonInvalidArgument, "organization and role are required")
	}
	return uc.authRepo.DeleteDepartmentGrant(ctx, orgID, roleID)
}

func (uc *UseCase) GetManagedUser(ctx context.Context, id int64) (*User, error) {
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return nil, ErrUnauthorized()
	}
	if !auth.IsServiceAccount {
		ids, global, err := uc.authRepo.AccessibleOrganizationIDs(ctx, auth.UserID, v1.OperationTemperateServiceGetUser)
		if err != nil {
			return nil, err
		}
		if !global {
			user, err := uc.authRepo.FindUserWithinOrganizations(ctx, id, ids)
			if err != nil {
				return nil, err
			}
			restrictUserDetails(user, ids)
			return user, nil
		}
	}
	return uc.authRepo.FindUserByID(ctx, id)
}

func (uc *UseCase) organizationReadScope(ctx context.Context, operation string) ([]int64, bool, error) {
	auth, ok := AuthFromContext(ctx)
	if !ok || auth.IsServiceAccount {
		return nil, true, nil
	}
	return uc.authRepo.AccessibleOrganizationIDs(ctx, auth.UserID, operation)
}

func restrictUserDetails(user *User, ids []int64) {
	if user.ManagerUser == nil || !slices.Contains(ids, user.ManagerUser.OrganizationUnitID) {
		user.ManagerUserID, user.ManagerUser = 0, nil
	}
	if user.EffectiveLeader == nil || !slices.Contains(ids, user.EffectiveLeader.OrganizationUnitID) {
		user.EffectiveLeaderID, user.EffectiveLeader = 0, nil
	}
	for _, summary := range []*User{user.ManagerUser, user.EffectiveLeader} {
		if summary != nil {
			summary.ManagerUserID = 0
		}
	}
	restrictOrganizationDetails(user.OrganizationUnit, ids)
	user.RoleScopes = slices.DeleteFunc(user.RoleScopes, func(scope UserRoleScope) bool {
		return !slices.Contains(ids, scope.OrganizationUnitID)
	})
	for _, scope := range user.RoleScopes {
		restrictOrganizationDetails(scope.OrganizationUnit, ids)
	}
}

func restrictOrganizationDetails(org *OrganizationUnit, ids []int64) {
	if org == nil {
		return
	}
	if !slices.Contains(ids, org.ParentID) {
		org.ParentID = 0
	}
	if org.LeaderUser == nil || !slices.Contains(ids, org.LeaderUser.OrganizationUnitID) {
		org.LeaderUserID, org.LeaderUser = 0, nil
	} else {
		org.LeaderUser.ManagerUserID = 0
	}
	org.Children = slices.DeleteFunc(org.Children, func(child OrganizationUnit) bool {
		return !slices.Contains(ids, child.ID)
	})
	for i := range org.Children {
		restrictOrganizationDetails(&org.Children[i], ids)
	}
}

func (uc *UseCase) OrganizationUnitForAudit(ctx context.Context, id int64) (*OrganizationUnit, error) {
	return uc.authRepo.GetOrganizationUnit(ctx, id)
}
