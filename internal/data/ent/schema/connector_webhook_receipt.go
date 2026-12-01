package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type ConnectorWebhookReceipt struct{ ent.Schema }

func (ConnectorWebhookReceipt) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(64).Immutable(),
		field.Time("expires_at").Immutable(),
	}
}

func (ConnectorWebhookReceipt) Indexes() []ent.Index {
	return []ent.Index{index.Fields("expires_at")}
}

func (ConnectorWebhookReceipt) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Table("connector_webhook_receipts")}
}
