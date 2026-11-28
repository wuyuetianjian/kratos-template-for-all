package data

import (
	"testing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

func TestExternalOrganizationLockBlocksManualChanges(t *testing.T) {
	r, ctx := newLeaderTestRepo(t)
	client := r.data.WriteEnt
	root := client.OrganizationUnit.Create().SetName("root").SetCode("root").SetSystem(true).SaveX(ctx)
	dept := client.OrganizationUnit.Create().SetName("finance").SetParentID(root.ID).SaveX(ctx)
	deletable := client.OrganizationUnit.Create().SetName("empty").SetParentID(root.ID).SaveX(ctx)
	member := client.User.Create().SetUsername("alice").SetPasswordHash("").SetOrganizationUnitID(dept.ID).SaveX(ctx)
	mode := client.SystemSetting.Create().SetKey("organization_external_managed").SetValue("true").SaveX(ctx)
	check := func(err error) {
		t.Helper()
		if errors.Reason(err) != "ORGANIZATION_EXTERNALLY_MANAGED" {
			t.Fatalf("expected external organization lock, got %v", err)
		}
	}
	_, err := r.CreateOrganizationUnit(ctx, &biz.CreateOrganizationUnit{ParentID: int64(root.ID), Name: "blocked"})
	check(err)
	_, err = r.UpdateOrganizationUnit(ctx, &biz.UpdateOrganizationUnit{ID: int64(dept.ID), Name: "blocked"})
	check(err)
	check(r.DeleteOrganizationUnit(ctx, int64(deletable.ID)))
	_, err = r.AssignUserOrganization(ctx, int64(member.ID), int64(root.ID))
	check(err)
	_, err = r.UpdateUser(ctx, &biz.UpdateUser{ID: int64(member.ID), OrganizationUnitID: int64(root.ID)})
	check(err)
	_, err = r.CreateUser(ctx, &biz.CreateUser{Username: "blocked", OrganizationUnitID: int64(dept.ID)})
	check(err)
	if _, err := r.UpdateUser(ctx, &biz.UpdateUser{ID: int64(member.ID), OrganizationUnitID: int64(dept.ID), DisplayName: "Alice"}); err != nil {
		t.Fatalf("updating an account without moving it: %v", err)
	}
	if _, err := r.CreateUser(ctx, &biz.CreateUser{Username: "local"}); err != nil {
		t.Fatalf("creating an account with the default organization: %v", err)
	}
	reader := client.Role.Create().SetName("reader").SaveX(ctx)
	if err := r.SetDepartmentGrant(ctx, int64(dept.ID), int64(reader.ID), false); err != nil {
		t.Fatalf("granting a department role: %v", err)
	}
	mode.Update().SetValue("false").ExecX(ctx)
	if _, err := r.AssignUserOrganization(ctx, int64(member.ID), int64(root.ID)); err != nil {
		t.Fatalf("moving an account after returning to local management: %v", err)
	}
}

func TestSystemSettingsPreserveExternalOrganizationModeWhenOmitted(t *testing.T) {
	r, ctx := newLeaderTestRepo(t)
	settings := NewSettingsRepo(r.data)
	write := func(mode *bool) {
		t.Helper()
		if err := settings.UpdateSettings(ctx, &biz.SystemSettings{OrganizationExternalManaged: mode}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want bool) {
		t.Helper()
		got, err := settings.GetSettings(ctx)
		if err != nil || got.IsOrganizationExternalManaged() != want {
			t.Fatalf("external mode = %v, error = %v, want %v", got.IsOrganizationExternalManaged(), err, want)
		}
	}
	read(false)
	enabled, disabled := true, false
	write(&enabled)
	write(nil)
	read(true)
	write(&disabled)
	read(false)
}
