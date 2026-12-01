package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type KnowledgeVectorRoute struct{ ent.Schema }

func (KnowledgeVectorRoute) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.Int32("revision").Positive(),
		field.JSON("state", json.RawMessage{}).Sensitive(),
	}
}

func (KnowledgeVectorRoute) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("knowledge_vector_routes")}
}
