package aiconfig

import (
	"slices"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"google.golang.org/protobuf/encoding/protojson"
)

const connectorPrefix = "connector:"

func connectorSecrets(c *conf.ConnectorSettings_Connector) map[string]*string {
	return map[string]*string{
		"feed":            &c.FeedToken,
		"authorization":   &c.AuthorizationToken,
		"content_account": &c.ContentAccountToken,
		"acl_account":     &c.AclAccountToken,
		"webhook":         &c.WebhookSecret,
		"native":          &c.NativeToken,
		"broker":          &c.BrokerToken,
		"delegation":      &c.DelegationSecret,
	}
}

func connectorKey(id, name string) string { return connectorPrefix + id + ":" + name }

func connectorSettings(config *conf.AI) []*conf.ConnectorSettings_Connector {
	return config.GetConnectors().GetInstances()
}

func clearConnectorCredentials(record Record, next *conf.AI) {
	if len(record.Settings) == 0 {
		return
	}
	before := &conf.AI{}
	if protojson.Unmarshal(record.Settings, before) != nil {
		return
	}
	old := make(map[string]*conf.ConnectorSettings_Connector)
	for _, item := range connectorSettings(before) {
		old[item.GetId()] = item
	}
	for _, item := range connectorSettings(next) {
		prior := old[item.GetId()]
		id := item.GetId()
		clearSlots := func(slots ...string) {
			for _, slot := range slots {
				delete(record.Credentials, connectorKey(id, slot))
			}
		}
		if prior.GetKind() != item.GetKind() || prior.GetSourceId() != item.GetSourceId() ||
			prior.GetDatasetId() != item.GetDatasetId() || prior.GetIdentityDomain() != item.GetIdentityDomain() ||
			prior.GetSpaceId() != item.GetSpaceId() {
			for name := range connectorSecrets(item) {
				clearSlots(name)
			}
			continue
		}
		if prior.GetFeedUrl() != item.GetFeedUrl() || !slices.Equal(prior.GetFeedCidrs(), item.GetFeedCidrs()) {
			clearSlots("feed", "webhook")
		}
		if prior.GetAuthorizationUrl() != item.GetAuthorizationUrl() || !slices.Equal(prior.GetAuthorizationCidrs(), item.GetAuthorizationCidrs()) {
			clearSlots("authorization")
		}
		if prior.GetNativeUrl() != item.GetNativeUrl() || !slices.Equal(prior.GetNativeCidrs(), item.GetNativeCidrs()) {
			clearSlots("native", "broker", "delegation")
		}
		if prior.GetBrokerUrl() != item.GetBrokerUrl() || !slices.Equal(prior.GetBrokerCidrs(), item.GetBrokerCidrs()) {
			clearSlots("broker", "delegation")
		}
	}
}
