package knowledge

import (
	"context"
	"net/http"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

func ProbeObjectStore(ctx context.Context, cfg *conf.KnowledgeGateway) error {
	store, err := newMinIO(cfg)
	if err != nil {
		return err
	}
	defer store.transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, cfg.GetOperationTimeout().AsDuration())
	defer cancel()
	exists, err := store.client.BucketExists(ctx, store.bucket)
	if err != nil || !exists {
		return unavailable()
	}
	return nil
}

func ProbeVectorStore(ctx context.Context, cfg *conf.KnowledgeSearch) error {
	store, err := newQdrant(cfg)
	if err != nil {
		return err
	}
	defer store.client.CloseIdleConnections()
	var response struct {
		Result *struct {
			Collections []struct{} `json:"collections"`
		} `json:"result"`
	}
	if _, err := store.call(ctx, http.MethodGet, "/collections", nil, &response); err != nil ||
		response.Result == nil || response.Result.Collections == nil {
		return unavailable()
	}
	return nil
}
