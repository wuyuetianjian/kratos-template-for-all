package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AIApproval struct{ ent.Schema }

func (AIApproval) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).Immutable(),
		field.String("status").MaxLen(32),
		field.JSON("state", json.RawMessage{}).Sensitive(),
	}
}

func (AIApproval) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_approvals")}
}
