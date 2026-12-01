package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"time"
)

type KnowledgeOutbox struct{ ent.Schema }

func (KnowledgeOutbox) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.String("lease_token").MaxLen(36).Default(""),
		field.Int32("attempts").NonNegative().Default(0),
		field.Time("available_at").Default(time.Now),
		field.Time("lease_until").Default(time.Now),
		field.Bool("done").Default(false),
	}
}

func (KnowledgeOutbox) Indexes() []ent.Index {
	return []ent.Index{index.Fields("done", "available_at", "lease_until")}
}

func (KnowledgeOutbox) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("knowledge_outbox")}
}
