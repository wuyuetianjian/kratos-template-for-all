package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AIAgent struct{ ent.Schema }

func (AIAgent) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).Immutable(),
		field.Int32("revision").Positive(),
		field.Bool("enabled").Default(false),
		field.JSON("state", json.RawMessage{}).Sensitive(),
	}
}

func (AIAgent) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_agents")}
}
