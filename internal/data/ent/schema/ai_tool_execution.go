package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AIToolExecution struct{ ent.Schema }

func (AIToolExecution) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).Immutable(),
		field.String("run_id").MaxLen(36).Immutable(),
		field.Int64("owner_id").Positive().Immutable(),
		field.String("status").MaxLen(32),
		field.JSON("state", json.RawMessage{}).Sensitive(),
		field.Time("created_at").Immutable(),
	}
}

func (AIToolExecution) Indexes() []ent.Index {
	return []ent.Index{index.Fields("run_id", "created_at", "id")}
}

func (AIToolExecution) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_tool_executions")}
}
