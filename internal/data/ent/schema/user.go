package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// User holds application account data.
type User struct {
	ent.Schema
}

// Fields of the User.
func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("username").NotEmpty().Unique(),
		field.String("password_hash").Sensitive(),
		field.String("display_name").Optional(),
		field.String("email").Optional(),
		field.Bool("disabled").Default(false),
		field.Uint32("daily_ai_token_budget").Default(0),
		field.Bool("system").Default(false),
		field.Bool("initial_password_used").Default(true),
		field.String("totp_secret").Optional().Sensitive(),
		field.Bool("totp_enabled").Default(false),
		field.String("source").Default("local"),
		field.JSON("auth_sources", []string{}).Optional(),
		field.String("theme_preset").Default("glass"),
		field.String("theme_mode").Default("light"),
		field.Text("theme_config").Optional().Default(""),
		field.Int("organization_unit_id").Optional().Nillable(),
		field.Int("manager_user_id").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

// Edges of the User.
func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("roles", Role.Type).StorageKey(edge.Table("auth_user_roles"), edge.Columns("user_id", "role_id")),
		edge.To("sessions", UserSession.Type),
		edge.To("role_scopes", UserRoleScope.Type),
		edge.To("organization_unit", OrganizationUnit.Type).
			Unique().
			Field("organization_unit_id"),
		edge.To("manager", User.Type).
			Unique().
			Field("manager_user_id"),
		edge.From("direct_reports", User.Type).Ref("manager"),
		edge.From("leading_organizations", OrganizationUnit.Type).Ref("leader_user"),
	}
}

// Annotations of the User.
func (User) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Table("auth_users"),
	}
}
