package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AIConversation struct{ ent.Schema }

func (AIConversation) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).Immutable(),
		field.Int64("owner_id").Positive().Immutable(),
		field.String("agent_id").Default("").MaxLen(36).Immutable(),
		field.String("title").Default("").MaxLen(255).Sensitive(),
		field.String("model_id").Default("").MaxLen(36),
		field.String("active_run_id").Optional().Nillable().MaxLen(36),
		field.Int32("sequence").NonNegative().Default(0),
		field.Bool("archived").Default(false),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (AIConversation) Indexes() []ent.Index {
	return []ent.Index{index.Fields("owner_id", "archived", "updated_at", "id")}
}

func (AIConversation) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_conversations")}
}
