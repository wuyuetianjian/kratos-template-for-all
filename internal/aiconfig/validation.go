package aiconfig

import (
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
	"google.golang.org/protobuf/proto"
)

func validateSettings(config *conf.AI) error {
	// Validate selected modules even while the global switch is off.
	candidate := proto.CloneOf(config)
	candidate.Enabled = true
	if _, err := modelcenter.NewCenter(nil, nil, candidate, nil, nil); err != nil {
		return v1.ErrorInvalidPayload("model_center: %v", err)
	}
	if _, err := agent.NewCenter(nil, nil, nil, candidate, nil); err != nil {
		return v1.ErrorInvalidPayload("chat: %v", err)
	}
	if _, err := authorization.NewCenter(nil, nil, nil, nil, candidate); err != nil {
		return v1.ErrorInvalidPayload("authorization: %v", err)
	}
	if _, err := knowledge.NewCenter(nil, nil, nil, candidate, nil); err != nil {
		return v1.ErrorInvalidPayload("knowledge: %v", err)
	}
	if _, err := knowledge.NewRetrieval(nil, nil, nil, candidate, nil); err != nil {
		return v1.ErrorInvalidPayload("retrieval: %v", err)
	}
	if err := agent.ValidateRuntime(candidate); err != nil {
		return v1.ErrorInvalidPayload("runtime: %v", err)
	}
	if _, err := connector.NewRegistry(candidate); err != nil {
		return v1.ErrorInvalidPayload("connectors: %v", err)
	}
	if err := connector.ValidateSyncCredentials(candidate); err != nil {
		return v1.ErrorInvalidPayload("connectors: %v", err)
	}
	return nil
}
