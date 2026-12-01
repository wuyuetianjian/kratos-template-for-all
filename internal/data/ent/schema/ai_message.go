package schema

import (
	"encoding/json"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AIMessage struct{ ent.Schema }

func (AIMessage) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).Immutable(),
		field.String("conversation_id").MaxLen(36).Immutable(),
		field.String("run_id").MaxLen(36).Immutable(),
		field.Int32("sequence").Positive().Immutable(),
		field.Enum("role").Values("user", "assistant").Immutable(),
		field.Text("content").Sensitive().Immutable(),
		field.JSON("provenance", json.RawMessage{}).Optional().Sensitive().Immutable(),
		field.Bool("in_context").Default(false),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (AIMessage) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("conversation_id", "sequence").Unique(),
		index.Fields("conversation_id", "in_context", "sequence"),
		index.Fields("run_id", "role").Unique(),
	}
}

func (AIMessage) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_messages")}
}
