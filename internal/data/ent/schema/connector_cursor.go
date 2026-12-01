package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ConnectorCursor struct{ ent.Schema }

func (ConnectorCursor) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.String("scope_key").MaxLen(64).Immutable(),
		field.String("cursor").MaxLen(1024).Default("").Sensitive(),
		field.Int64("wake").NonNegative().Default(0),
		field.Int64("sequence").NonNegative().Default(0),
		field.String("lease_token").MaxLen(36).Default("").Sensitive(),
		field.Time("lease_until"),
		field.Time("next_poll_at"),
		field.Time("last_success_at").Optional().Nillable(),
		field.String("error_code").MaxLen(64).Default(""),
	}
}

func (ConnectorCursor) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("connector_cursors")}
}
