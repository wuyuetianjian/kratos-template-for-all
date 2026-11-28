package data

import (
	"testing"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

func countTreeNodes(nodes []biz.OrganizationUnit) int {
	total := 0
	for _, n := range nodes {
		total += 1 + countTreeNodes(n.Children)
	}
	return total
}

func TestBuildOrganizationTreeDeterministicMultiLevel(t *testing.T) {
	flat := []biz.OrganizationUnit{
		{ID: 1, ParentID: 0, Name: "root", Code: "root", SortOrder: 0},
		{ID: 2, ParentID: 1, Name: "dept-a", SortOrder: 10},
		{ID: 3, ParentID: 1, Name: "dept-b", SortOrder: 20},
		{ID: 4, ParentID: 2, Name: "team-a1", SortOrder: 10},
		{ID: 5, ParentID: 2, Name: "team-a2", SortOrder: 20},
		{ID: 6, ParentID: 4, Name: "squad-a1a", SortOrder: 10},
		{ID: 7, ParentID: 3, Name: "team-b1", SortOrder: 10},
	}

	// Run 200 times to catch any Go map iteration randomness regressions.
	for run := 0; run < 200; run++ {
		tree := buildOrganizationTree(flat)
		if len(tree) != 1 {
			t.Fatalf("run %d: expected 1 root, got %d", run, len(tree))
		}
		if got := countTreeNodes(tree); got != len(flat) {
			t.Fatalf("run %d: expected %d total nodes, got %d", run, len(flat), got)
		}
		root := tree[0]
		if len(root.Children) != 2 || root.Children[0].ID != 2 || root.Children[1].ID != 3 {
			t.Fatalf("run %d: unexpected level-2 children: %+v", run, root.Children)
		}
		deptA := root.Children[0]
		if len(deptA.Children) != 2 || deptA.Children[0].ID != 4 || deptA.Children[1].ID != 5 {
			t.Fatalf("run %d: unexpected level-3 children under dept-a: %+v", run, deptA.Children)
		}
		teamA1 := deptA.Children[0]
		if len(teamA1.Children) != 1 || teamA1.Children[0].ID != 6 {
			t.Fatalf("run %d: unexpected level-4 children under team-a1: %+v", run, teamA1.Children)
		}
	}
}

func TestBuildOrganizationTreeChildrenBeforeParentInput(t *testing.T) {
	// Even when children appear before their parents in the flat slice, the tree must remain complete.
	flat := []biz.OrganizationUnit{
		{ID: 6, ParentID: 4, Name: "squad"},
		{ID: 4, ParentID: 2, Name: "team"},
		{ID: 2, ParentID: 1, Name: "dept"},
		{ID: 1, ParentID: 0, Name: "root"},
	}

	tree := buildOrganizationTree(flat)
	if len(tree) != 1 || countTreeNodes(tree) != 4 {
		t.Fatalf("expected 1 root with 4 total nodes, got roots=%d total=%d", len(tree), countTreeNodes(tree))
	}
	if tree[0].Children[0].Children[0].Children[0].ID != 6 {
		t.Fatalf("expected leaf node 6 at depth 4, got %+v", tree)
	}
}
