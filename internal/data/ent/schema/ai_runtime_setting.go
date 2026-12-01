package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AIRuntimeSetting struct{ ent.Schema }

func (AIRuntimeSetting) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(32).Immutable(),
		field.JSON("settings", json.RawMessage{}).Sensitive(),
		field.JSON("credentials", map[string][]byte{}).Sensitive(),
	}
}

func (AIRuntimeSetting) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_runtime_settings")}
}
