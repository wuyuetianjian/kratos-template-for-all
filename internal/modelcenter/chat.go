package modelcenter

import (
	"context"
	"slices"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

type ChatOption struct {
	ID        string
	Name      string
	IsDefault bool
}

type modelVersionKey struct{}

type modelVersion struct {
	id      string
	version int32
}

func WithExpectedVersion(ctx context.Context, id string, version int32) context.Context {
	return context.WithValue(ctx, modelVersionKey{}, modelVersion{id: id, version: version})
}

func (c *Center) ResolveChat(ctx context.Context, id string) (Model, error) {
	record, err := c.resolve(ctx, LLM, id)
	if err != nil {
		return Model{}, err
	}
	if !slices.Contains(record.ApprovedClasses, Internal) {
		return Model{}, v1.ErrorModelAccessDenied("model cannot process internal chat")
	}
	return c.modelView(record), nil
}

func (c *Center) ChatModels(ctx context.Context) ([]ChatOption, error) {
	if err := c.checkUser(ctx); err != nil {
		return nil, err
	}
	if !biz.HasOperation(ctx, UseOperation) {
		return nil, v1.ErrorModelAccessDenied("model access denied")
	}
	const pageSize = 100
	var models []ChatOption
	for after := ""; ; {
		records, err := c.repo.List(ctx, LLM, after, pageSize)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			if _, err := c.approvedEndpoint(record); err == nil && slices.Contains(record.ApprovedClasses, Internal) {
				models = append(models, ChatOption{ID: record.ID, Name: record.Definition.Name, IsDefault: record.IsDefault})
			}
		}
		if len(records) < pageSize {
			return models, nil
		}
		after = records[len(records)-1].ID
	}
}
