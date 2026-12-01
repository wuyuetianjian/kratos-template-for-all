package schema

import (
	"encoding/json"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type ExternalIdentity struct{ ent.Schema }

func (ExternalIdentity) Fields() []ent.Field {
	return []ent.Field{
		field.String("source_id").MaxLen(128).Immutable(),
		field.Int64("user_id").Positive().Immutable(),
		field.Int32("version").Positive(),
		field.String("subject_hash").MaxLen(64).Optional().Nillable().Sensitive(),
		field.JSON("binding", json.RawMessage{}).Sensitive(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ExternalIdentity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("source_id", "user_id").Unique(),
		index.Fields("source_id", "subject_hash").Unique(),
	}
}

func (ExternalIdentity) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("external_identities")}
}
