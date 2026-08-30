package data

import (
	"context"
	"database/sql"
	"testing"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/enttest"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"
)

func newLeaderTestRepo(t *testing.T) (*authRepo, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:leader?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	client := enttest.NewClient(t, enttest.WithOptions(ent.Driver(entsql.OpenDB(dialect.SQLite, db))))
	t.Cleanup(func() { _ = client.Close() })
	return &authRepo{data: &Data{ReadEnt: client, WriteEnt: client}}, ctx
}

func TestEffectiveLeaderUsesDepartmentLeaderForMember(t *testing.T) {
	repo, ctx := newLeaderTestRepo(t)
	root := repo.data.WriteEnt.OrganizationUnit.Create().SetName("root").SetCode("root").SaveX(ctx)
	leader := repo.data.WriteEnt.User.Create().SetUsername("leader").SetPasswordHash("").SetOrganizationUnitID(root.ID).SaveX(ctx)
	member := repo.data.WriteEnt.User.Create().SetUsername("member").SetPasswordHash("").SetOrganizationUnitID(root.ID).SaveX(ctx)
	repo.data.WriteEnt.OrganizationUnit.UpdateOneID(root.ID).SetLeaderUserID(leader.ID).ExecX(ctx)

	user, err := repo.FindUserByID(ctx, int64(member.ID))
	if err != nil {
		t.Fatal(err)
	}
	if user.EffectiveLeaderID != int64(leader.ID) {
		t.Fatalf("effective leader id = %d, want %d", user.EffectiveLeaderID, leader.ID)
	}
}

func TestEffectiveLeaderUsesAncestorLeaderForDepartmentLeader(t *testing.T) {
	repo, ctx := newLeaderTestRepo(t)
	root := repo.data.WriteEnt.OrganizationUnit.Create().SetName("root").SetCode("root").SaveX(ctx)
	child := repo.data.WriteEnt.OrganizationUnit.Create().SetName("child").SetParentID(root.ID).SaveX(ctx)
	rootLeader := repo.data.WriteEnt.User.Create().SetUsername("root-leader").SetPasswordHash("").SetOrganizationUnitID(root.ID).SaveX(ctx)
	childLeader := repo.data.WriteEnt.User.Create().SetUsername("child-leader").SetPasswordHash("").SetOrganizationUnitID(child.ID).SaveX(ctx)
	repo.data.WriteEnt.OrganizationUnit.UpdateOneID(root.ID).SetLeaderUserID(rootLeader.ID).ExecX(ctx)
	repo.data.WriteEnt.OrganizationUnit.UpdateOneID(child.ID).SetLeaderUserID(childLeader.ID).ExecX(ctx)

	user, err := repo.FindUserByID(ctx, int64(childLeader.ID))
	if err != nil {
		t.Fatal(err)
	}
	if user.EffectiveLeaderID != int64(rootLeader.ID) {
		t.Fatalf("effective leader id = %d, want %d", user.EffectiveLeaderID, rootLeader.ID)
	}
}

func TestEffectiveLeaderUsesNearestAncestorWhenCurrentMissing(t *testing.T) {
	repo, ctx := newLeaderTestRepo(t)
	root := repo.data.WriteEnt.OrganizationUnit.Create().SetName("root").SetCode("root").SaveX(ctx)
	child := repo.data.WriteEnt.OrganizationUnit.Create().SetName("child").SetParentID(root.ID).SaveX(ctx)
	rootLeader := repo.data.WriteEnt.User.Create().SetUsername("root-leader").SetPasswordHash("").SetOrganizationUnitID(root.ID).SaveX(ctx)
	member := repo.data.WriteEnt.User.Create().SetUsername("member").SetPasswordHash("").SetOrganizationUnitID(child.ID).SaveX(ctx)
	repo.data.WriteEnt.OrganizationUnit.UpdateOneID(root.ID).SetLeaderUserID(rootLeader.ID).ExecX(ctx)

	user, err := repo.FindUserByID(ctx, int64(member.ID))
	if err != nil {
		t.Fatal(err)
	}
	if user.EffectiveLeaderID != int64(rootLeader.ID) {
		t.Fatalf("effective leader id = %d, want %d", user.EffectiveLeaderID, rootLeader.ID)
	}
}

func TestEffectiveLeaderUsesManagerOverride(t *testing.T) {
	repo, ctx := newLeaderTestRepo(t)
	root := repo.data.WriteEnt.OrganizationUnit.Create().SetName("root").SetCode("root").SaveX(ctx)
	departmentLeader := repo.data.WriteEnt.User.Create().SetUsername("department-leader").SetPasswordHash("").SetOrganizationUnitID(root.ID).SaveX(ctx)
	manager := repo.data.WriteEnt.User.Create().SetUsername("manager").SetPasswordHash("").SetOrganizationUnitID(root.ID).SaveX(ctx)
	member := repo.data.WriteEnt.User.Create().SetUsername("member").SetPasswordHash("").SetOrganizationUnitID(root.ID).SetManagerUserID(manager.ID).SaveX(ctx)
	repo.data.WriteEnt.OrganizationUnit.UpdateOneID(root.ID).SetLeaderUserID(departmentLeader.ID).ExecX(ctx)

	user, err := repo.FindUserByID(ctx, int64(member.ID))
	if err != nil {
		t.Fatal(err)
	}
	if user.EffectiveLeaderID != int64(manager.ID) {
		t.Fatalf("effective leader id = %d, want %d", user.EffectiveLeaderID, manager.ID)
	}
}
