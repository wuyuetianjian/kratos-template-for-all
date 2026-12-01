package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type KnowledgeTask struct{ ent.Schema }

func (KnowledgeTask) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.String("source_id").MaxLen(128).Immutable(),
		field.String("dataset_id").MaxLen(255).Immutable(),
		field.JSON("state", json.RawMessage{}).Sensitive(),
	}
}

func (KnowledgeTask) Indexes() []ent.Index {
	return []ent.Index{index.Fields("source_id", "dataset_id")}
}

func (KnowledgeTask) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("knowledge_ingestion_tasks")}
}
