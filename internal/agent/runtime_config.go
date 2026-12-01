package agent

import (
	"errors"
	"time"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

type runtimeLimits struct {
	enabled                               bool
	concurrent, maxRunTokens, resultBytes int
	dailyTokens                           int64
	toolTimeout, approvalTTL              time.Duration
}

func parseRuntime(config *conf.AI) (runtimeLimits, error) {
	settings := config.GetRuntime()
	limits := runtimeLimits{enabled: config.GetEnabled() && settings.GetEnabled()}
	if !limits.enabled {
		return limits, nil
	}
	if !config.GetChat().GetEnabled() || !config.GetAuthorization().GetEnabled() {
		return limits, errors.New("runtime.enabled requires chat.enabled and authorization.enabled")
	}
	limits.concurrent = int(settings.GetMaxConcurrentRuns())
	limits.maxRunTokens, limits.dailyTokens, limits.resultBytes = int(settings.GetMaxRunTokens()), int64(settings.GetDailyTokenBudget()), int(settings.GetToolResultMaxBytes())
	limits.toolTimeout, limits.approvalTTL = settings.GetToolTimeout().AsDuration(), settings.GetApprovalTtl().AsDuration()
	if limits.concurrent < 1 || limits.concurrent > 32 ||
		limits.maxRunTokens < 256 || limits.maxRunTokens > 262144 || limits.dailyTokens <= 0 ||
		limits.resultBytes < 256 || limits.resultBytes > 1<<16 || limits.toolTimeout <= 0 || limits.toolTimeout > time.Minute ||
		limits.approvalTTL <= 0 || limits.approvalTTL > config.GetChat().GetRunTimeout().AsDuration() || len(settings.GetMcpTools()) > 32 {
		return limits, errors.New("invalid runtime limits or approval timeout")
	}
	return limits, nil
}

func ValidateRuntime(config *conf.AI) error {
	limits, err := parseRuntime(config)
	if err != nil {
		return err
	}
	if config.GetWebSearch().GetEnabled() {
		if !limits.enabled {
			return errors.New("web_search.enabled requires runtime.enabled")
		}
		client, err := newWebSearch(config.GetWebSearch(), limits.toolTimeout)
		if err != nil {
			return err
		}
		client.client.CloseIdleConnections()
	}
	if !limits.enabled {
		return nil
	}
	_, err = compileMCP(config.GetRuntime().GetMcpTools(), limits)
	return err
}
