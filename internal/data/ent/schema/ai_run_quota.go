package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AIRunQuota struct{ ent.Schema }

func (AIRunQuota) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("day").MaxLen(10),
		field.Int64("reserved_tokens").NonNegative(),
		field.Int64("lock").NonNegative().Default(0),
	}
}

func (AIRunQuota) Indexes() []ent.Index { return []ent.Index{index.Fields("day")} }

func (AIRunQuota) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_run_quotas")}
}
