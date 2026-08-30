package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// OrganizationUnit models a department or team in the organization tree.
type OrganizationUnit struct {
	ent.Schema
}

// Fields of the OrganizationUnit.
func (OrganizationUnit) Fields() []ent.Field {
	return []ent.Field{
		field.Int("parent_id").Optional().Nillable(),
		field.String("name").NotEmpty(),
		field.String("code").Optional(),
		field.String("description").Optional(),
		field.Int("sort_order").Default(0),
		field.Bool("disabled").Default(false),
		field.Bool("system").Default(false),
		field.Int("leader_user_id").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

// Edges of the OrganizationUnit.
func (OrganizationUnit) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("children", OrganizationUnit.Type).
			From("parent").
			Unique().
			Field("parent_id"),
		edge.From("users", User.Type).Ref("organization_unit"),
		edge.To("leader_user", User.Type).
			Unique().
			Field("leader_user_id"),
		edge.To("role_scopes", UserRoleScope.Type),
	}
}

// Indexes of the OrganizationUnit.
func (OrganizationUnit) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("code").Unique(),
		index.Fields("parent_id", "name").Unique(),
	}
}

// Annotations of the OrganizationUnit.
func (OrganizationUnit) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Table("auth_organization_units"),
	}
}
