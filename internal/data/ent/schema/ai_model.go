package schema

import (
	"encoding/json"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AIModel struct {
	ent.Schema
}

func (AIModel) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable().NotEmpty().MaxLen(36),
		field.Enum("kind").Values("llm", "embedding", "rerank").Immutable(),
		field.JSON("definition", json.RawMessage{}),
		field.Bytes("encrypted_key").Optional().Sensitive(),
		field.Int32("version").Positive().Default(1),
		field.JSON("approved_classes", []string{}).Optional(),
		field.String("approval_policy").Optional().MaxLen(64),
		field.String("default_kind").Optional().Nillable().Unique(),
		field.Bool("deleted").Default(false),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (AIModel) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_models")}
}
