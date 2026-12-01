package schema

import (
	"encoding/json"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AuthorizationSource struct{ ent.Schema }

func (AuthorizationSource) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(128).Immutable(),
		field.Int32("epoch").Positive(),
		field.JSON("policy", json.RawMessage{}).Sensitive(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (AuthorizationSource) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("external_systems")}
}
