package data

import (
	"context"
	"slices"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/departmentgrant"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/predicate"
)

func (r *authRepo) ListDepartmentGrants(ctx context.Context, orgID int64) ([]biz.DepartmentGrant, error) {
	client := r.data.WriteEnt
	if _, err := client.OrganizationUnit.Get(ctx, int(orgID)); err != nil {
		return nil, departmentGrantLookupError(err, "organization not found")
	}
	rows, err := client.DepartmentGrant.Query().Where(departmentgrant.OrganizationUnitID(int(orgID))).
		WithRole().Order(ent.Asc(departmentgrant.FieldRoleID)).All(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]biz.DepartmentGrant, 0, len(rows))
	for _, row := range rows {
		if row.Edges.Role == nil {
			continue
		}
		result = append(result, biz.DepartmentGrant{
			RoleID: int64(row.RoleID), RoleName: row.Edges.Role.Name, IncludeDescendants: row.IncludeDescendants,
		})
	}
	return result, nil
}

func departmentGrantLookupError(err error, message string) error {
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, message)
	}
	return err
}

func (r *authRepo) SetDepartmentGrant(ctx context.Context, orgID, roleID int64, descendants bool) error {
	client := r.data.WriteEnt
	org, err := client.OrganizationUnit.Get(ctx, int(orgID))
	if err != nil {
		return departmentGrantLookupError(err, "organization not found")
	}
	if org.Disabled {
		return errors.BadRequest(bizReasonInvalidHierarchy, "disabled organization cannot be used for authorization")
	}
	role, err := client.Role.Get(ctx, int(roleID))
	if err != nil {
		return departmentGrantLookupError(err, "role not found")
	}
	_, allowed, err := r.departmentRolePermissions(ctx, role)
	if err != nil {
		return err
	}
	if !allowed {
		return errors.Forbidden(bizReasonSystemProtected, "cannot grant a system administrator role to a department")
	}
	key := departmentGrantKey(orgID, roleID)
	count, err := client.DepartmentGrant.Update().Where(key...).SetIncludeDescendants(descendants).Save(ctx)
	if err != nil || count > 0 {
		return err
	}
	err = client.DepartmentGrant.Create().SetOrganizationUnitID(int(orgID)).SetRoleID(int(roleID)).
		SetIncludeDescendants(descendants).Exec(ctx)
	if ent.IsConstraintError(err) {
		// Another writer may have created this grant after the update.
		count, updateErr := client.DepartmentGrant.Update().Where(key...).SetIncludeDescendants(descendants).Save(ctx)
		if updateErr != nil || count > 0 {
			return updateErr
		}
		// Some drivers report zero changed rows when the stored value already matches.
		matches, queryErr := client.DepartmentGrant.Query().Where(key...).
			Where(departmentgrant.IncludeDescendants(descendants)).Exist(ctx)
		if queryErr != nil || matches {
			return queryErr
		}
	}
	return err
}

func (r *authRepo) DeleteDepartmentGrant(ctx context.Context, orgID, roleID int64) error {
	_, err := r.data.WriteEnt.DepartmentGrant.Delete().Where(departmentGrantKey(orgID, roleID)...).Exec(ctx)
	return err
}

func (r *authRepo) departmentRolePermissions(ctx context.Context, role *ent.Role) ([]biz.Permission, bool, error) {
	roles := []biz.Role{}
	permissions := map[int]biz.Permission{}
	primary := &Data{ReadEnt: r.data.WriteEnt}
	if err := collectRolePermissions(ctx, primary, role, map[int]struct{}{}, permissions, &roles); err != nil {
		return nil, false, err
	}
	if slices.ContainsFunc(roles, func(role biz.Role) bool { return role.Name == "Admin" }) {
		return nil, false, nil
	}
	result := make([]biz.Permission, 0, len(permissions))
	for _, permission := range permissions {
		if permission.Module == "system" && permission.Action == "*" {
			return nil, false, nil
		}
		result = append(result, permission)
	}
	return result, true, nil
}

func (r *authRepo) DepartmentOrganizationIDs(ctx context.Context, userID int64, operation string) ([]int64, error) {
	if !biz.IsDepartmentScopedOperation(operation) {
		return nil, nil
	}
	client := r.data.WriteEnt
	user, err := client.User.Get(ctx, int(userID))
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	memberID := intPtrValue(user.OrganizationUnitID)
	if memberID == 0 || user.Disabled {
		return nil, nil
	}

	// Load the hierarchy once so membership and target scopes use the same tree.
	orgs, err := client.OrganizationUnit.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int]*ent.OrganizationUnit, len(orgs))
	children := make(map[int][]int)
	for _, org := range orgs {
		byID[org.ID] = org
		if !org.Disabled {
			parent := intPtrValue(org.ParentID)
			children[parent] = append(children[parent], org.ID)
		}
	}
	ancestors := make([]int, 0)
	seen := map[int]bool{}
	for id := memberID; id != 0 && !seen[id]; {
		org := byID[id]
		if org == nil || org.Disabled {
			break
		}
		seen[id] = true
		ancestors = append(ancestors, id)
		id = intPtrValue(org.ParentID)
	}
	if len(ancestors) == 0 {
		return nil, nil
	}
	grants, err := client.DepartmentGrant.Query().Where(departmentgrant.OrganizationUnitIDIn(ancestors...),
		departmentgrant.Or(departmentgrant.OrganizationUnitID(memberID), departmentgrant.IncludeDescendants(true))).
		WithRole().All(ctx)
	if err != nil {
		return nil, err
	}
	inScope := map[int64]bool{}
	expanded := map[int]bool{}
	for _, grant := range grants {
		if grant.Edges.Role == nil {
			continue
		}
		permissions, allowed, err := r.departmentRolePermissions(ctx, grant.Edges.Role)
		if ent.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !allowed || !hasBizPermission(nil, permissions, operation) {
			continue
		}
		inScope[int64(grant.OrganizationUnitID)] = true
		if !grant.IncludeDescendants {
			continue
		}
		queue := []int{grant.OrganizationUnitID}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if expanded[id] {
				continue
			}
			expanded[id] = true
			inScope[int64(id)] = true
			queue = append(queue, children[id]...)
		}
	}
	result := make([]int64, 0, len(inScope))
	for id := range inScope {
		result = append(result, id)
	}
	return result, nil
}

func departmentGrantKey(orgID, roleID int64) []predicate.DepartmentGrant {
	return []predicate.DepartmentGrant{departmentgrant.OrganizationUnitID(int(orgID)), departmentgrant.RoleID(int(roleID))}
}
