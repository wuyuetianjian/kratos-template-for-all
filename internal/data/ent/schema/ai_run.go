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

type AIRun struct{ ent.Schema }

func (AIRun) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).Immutable(),
		field.Int64("owner_id").Positive().Immutable(),
		field.String("conversation_id").MaxLen(36).Immutable(),
		field.String("agent_id").Default("").MaxLen(36).Immutable(),
		field.Int32("agent_revision").NonNegative().Default(0).Immutable(),
		field.Uint32("token_budget").Default(0).Immutable(),
		field.String("session_hash").Default("").MaxLen(128).Sensitive().Immutable(),
		field.JSON("checkpoint", json.RawMessage{}).Optional().Sensitive(),
		field.Int32("state_lock").NonNegative().Default(0),
		field.String("approval_id").Default("").MaxLen(36),
		field.String("model_id").MaxLen(36).Immutable(),
		field.Int32("model_version").Positive().Immutable(),
		field.String("client_request_id").MaxLen(36).Immutable(),
		field.String("request_digest").MaxLen(64).Sensitive().Immutable(),
		field.Enum("status").Values("running", "waiting_approval", "completed", "cancelled", "timed_out", "failed").Default("running"),
		field.String("error_code").MaxLen(64).Default(""),
		field.Int64("input_tokens").NonNegative().Optional().Nillable(),
		field.Int64("output_tokens").NonNegative().Optional().Nillable(),
		field.Int64("total_tokens").NonNegative().Optional().Nillable(),
		field.Time("started_at").Default(time.Now).Immutable(),
		field.Time("deadline_at").Immutable(),
		field.Time("finished_at").Optional().Nillable(),
	}
}

func (AIRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("conversation_id", "client_request_id").Unique(),
		index.Fields("owner_id", "id"),
		index.Fields("owner_id", "status", "deadline_at"),
	}
}

func (AIRun) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("ai_runs")}
}
