package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type KnowledgeSync struct{ ent.Schema }

func (KnowledgeSync) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.String("source_id").MaxLen(128).Immutable(),
		field.String("dataset_id").MaxLen(255).Immutable(),
		field.JSON("state", json.RawMessage{}).Sensitive(),
	}
}

func (KnowledgeSync) Indexes() []ent.Index {
	return []ent.Index{index.Fields("source_id", "dataset_id")}
}

func (KnowledgeSync) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("knowledge_sync_runs")}
}
