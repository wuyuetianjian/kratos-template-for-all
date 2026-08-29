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

// UserRoleScope grants a role to a user within an organization subtree.
type UserRoleScope struct {
	ent.Schema
}

// Fields of the UserRoleScope.
func (UserRoleScope) Fields() []ent.Field {
	return []ent.Field{
		field.Int("user_id"),
		field.Int("role_id"),
		field.Int("organization_unit_id"),
		field.Bool("include_descendants").Default(true),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

// Edges of the UserRoleScope.
func (UserRoleScope) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).
			Ref("role_scopes").
			Unique().
			Required().
			Field("user_id"),
		edge.From("role", Role.Type).
			Ref("role_scopes").
			Unique().
			Required().
			Field("role_id"),
		edge.From("organization_unit", OrganizationUnit.Type).
			Ref("role_scopes").
			Unique().
			Required().
			Field("organization_unit_id"),
	}
}

// Indexes of the UserRoleScope.
func (UserRoleScope) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "role_id", "organization_unit_id").Unique(),
	}
}

// Annotations of the UserRoleScope.
func (UserRoleScope) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Table("auth_user_role_scopes"),
	}
}
