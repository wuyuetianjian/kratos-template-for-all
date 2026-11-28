package data

import (
	"slices"
	"testing"

	"github.com/go-kratos/kratos/v3/errors"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

func TestDepartmentGrantTracksMembership(t *testing.T) {
	r, ctx := newLeaderTestRepo(t)
	dept := r.data.WriteEnt.OrganizationUnit.Create().SetName("finance").SaveX(ctx)
	child := r.data.WriteEnt.OrganizationUnit.Create().SetName("payroll").SetParentID(dept.ID).SaveX(ctx)
	other := r.data.WriteEnt.OrganizationUnit.Create().SetName("sales").SaveX(ctx)
	member := r.data.WriteEnt.User.Create().SetUsername("member").SetPasswordHash("").SetOrganizationUnitID(dept.ID).SaveX(ctx)
	module := r.data.WriteEnt.Module.Create().SetName("users").SaveX(ctx)
	perm := r.data.WriteEnt.Permission.Create().SetModuleID(module.ID).SetAction("*").SetOperation("/temperate.v1.TemperateService/*").SaveX(ctx)
	role := r.data.WriteEnt.Role.Create().SetName("reader").AddPermissionIDs(perm.ID).SaveX(ctx)
	check := func(operation string, want ...int64) {
		t.Helper()
		got, global, err := r.AccessibleOrganizationIDs(ctx, int64(member.ID), operation)
		slices.Sort(got)
		if err != nil || global || !slices.Equal(got, want) {
			t.Fatalf("%s: scope=%v global=%v error=%v, want %v", operation, got, global, err, want)
		}
	}
	set := func(descendants bool) {
		t.Helper()
		if err := r.SetDepartmentGrant(ctx, int64(dept.ID), int64(role.ID), descendants); err != nil {
			t.Fatal(err)
		}
	}
	read := v1.OperationTemperateServiceListUsers
	set(false)
	check(read, int64(dept.ID))
	r.data.WriteEnt.User.UpdateOneID(member.ID).SetOrganizationUnitID(child.ID).ExecX(ctx)
	check(read)
	set(true)
	check(read, int64(dept.ID), int64(child.ID))
	outside := r.data.WriteEnt.User.Create().SetUsername("outside").SetPasswordHash("").SetOrganizationUnitID(other.ID).SaveX(ctx)
	scopeIDs, _, err := r.AccessibleOrganizationIDs(ctx, int64(member.ID), read)
	if err != nil {
		t.Fatal(err)
	}
	users, total, err := r.ListUsersByOrganizations(ctx, biz.Page{Size: 20}, scopeIDs)
	if err != nil || total != 1 || len(users) != 1 || users[0].ID != int64(member.ID) {
		t.Fatalf("scoped list: users=%v total=%d err=%v", users, total, err)
	}
	if _, err := r.FindUserWithinOrganizations(ctx, int64(outside.ID), scopeIDs); !errors.IsNotFound(err) {
		t.Fatalf("cross-department user access: got %v, want not found", err)
	}
	check(v1.OperationTemperateServiceUpdateSystemSettings)
	r.data.WriteEnt.OrganizationUnit.UpdateOneID(child.ID).SetParentID(other.ID).ExecX(ctx)
	check(read)
	r.data.WriteEnt.User.UpdateOneID(member.ID).SetOrganizationUnitID(dept.ID).ExecX(ctx)
	check(read, int64(dept.ID))
	if err := r.DeleteDepartmentGrant(ctx, int64(dept.ID), int64(role.ID)); err != nil {
		t.Fatal(err)
	}
	check(read)
}

func TestDepartmentGrantRejectsInheritedAdministrator(t *testing.T) {
	r, ctx := newLeaderTestRepo(t)
	dept := r.data.WriteEnt.OrganizationUnit.Create().SetName("finance").SaveX(ctx)
	admin := r.data.WriteEnt.Role.Create().SetName("Admin").SetSystem(true).SaveX(ctx)
	role := r.data.WriteEnt.Role.Create().SetName("delegated").AddParentIDs(admin.ID).SaveX(ctx)
	if err := r.SetDepartmentGrant(ctx, int64(dept.ID), int64(role.ID), false); !errors.IsForbidden(err) {
		t.Fatalf("granting a role that inherits Admin: got %v, want forbidden", err)
	}
	grants, err := r.ListDepartmentGrants(ctx, int64(dept.ID))
	if err != nil || len(grants) != 0 {
		t.Fatalf("rejected grant changed the department: grants=%v err=%v", grants, err)
	}
}
