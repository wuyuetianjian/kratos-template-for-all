package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type KnowledgeIndexJob struct{ ent.Schema }

func (KnowledgeIndexJob) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.String("scope").MaxLen(64).Immutable(),
		field.JSON("state", json.RawMessage{}).Sensitive().Immutable(),
		field.Time("available_at"),
		field.Time("lease_until"),
		field.String("lease_token").MaxLen(36).Default(""),
		field.Int32("attempts").NonNegative().Default(0),
		field.String("failure").MaxLen(80).Default(""),
	}
}

func (KnowledgeIndexJob) Indexes() []ent.Index {
	return []ent.Index{index.Fields("scope", "lease_until")}
}

func (KnowledgeIndexJob) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("knowledge_index_jobs")}
}
