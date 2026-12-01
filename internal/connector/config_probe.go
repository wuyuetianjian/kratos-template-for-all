package connector

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"google.golang.org/protobuf/proto"
)

func Probe(ctx context.Context, config *conf.AI, cfg *conf.ConnectorSettings_Connector) error {
	candidate := proto.CloneOf(config)
	if candidate.GetAuthorization() == nil || candidate.GetKnowledge() == nil {
		return invalid("Connector requires authorization and knowledge settings")
	}
	candidate.Enabled = true
	candidate.Authorization.Enabled = true
	candidate.Knowledge.Enabled = true
	candidate.Connectors.Enabled = true
	candidate.Connectors.Instances = []*conf.ConnectorSettings_Connector{cfg}
	registry, err := NewRegistry(candidate)
	if err != nil {
		return err
	}
	if err := ValidateSyncCredentials(candidate); err != nil {
		return err
	}
	adapter := registry.items[cfg.GetId()].adapter
	switch adapter := adapter.(type) {
	case *restConnector:
		defer adapter.feed.client.CloseIdleConnections()
		defer adapter.authorization.client.CloseIdleConnections()
	case *confluence:
		defer adapter.feed.client.CloseIdleConnections()
		defer adapter.native.client.CloseIdleConnections()
		defer adapter.broker.client.CloseIdleConnections()
	}
	request := ChangeRequest{RequestID: uuid.NewString(), Source: cfg.GetSourceId(), Dataset: cfg.GetDatasetId(), Limit: 1}
	page, err := adapter.ListChanges(ctx, request)
	if err != nil {
		return err
	}
	if err := validatePage(request, page); err != nil {
		return err
	}
	switch adapter := adapter.(type) {
	case *restConnector:
		return adapter.authorization.probe(ctx, cfg.GetAuthorizationToken())
	case *confluence:
		var space struct {
			ID string `json:"id"`
		}
		_, err := adapter.native.request(ctx, http.MethodGet, "/api/v2/spaces/"+cfg.GetSpaceId(), nil, cfg.GetNativeToken(), "", nil, &space)
		if err != nil || space.ID != cfg.GetSpaceId() {
			return unavailable()
		}
		return adapter.broker.probe(ctx, cfg.GetBrokerToken())
	default:
		return unavailable()
	}
}

func (e *endpoint) probe(ctx context.Context, token string) error {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, e.url.String(), nil)
	if err != nil {
		return unavailable()
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := e.client.Do(request)
	if err != nil {
		return unavailable()
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return unavailable()
	}
	return nil
}
