package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type DepartmentGrant struct {
	ent.Schema
}

func (DepartmentGrant) Fields() []ent.Field {
	return []ent.Field{
		field.Int("organization_unit_id").Immutable(),
		field.Int("role_id").Immutable(),
		field.Bool("include_descendants").Default(false),
	}
}

func (DepartmentGrant) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("organization_unit", OrganizationUnit.Type).Field("organization_unit_id").Unique().Required().Immutable(),
		edge.To("role", Role.Type).Field("role_id").Unique().Required().Immutable(),
	}
}

func (DepartmentGrant) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_unit_id", "role_id").Unique(),
		index.Fields("role_id"),
	}
}
