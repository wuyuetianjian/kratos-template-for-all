//go:build wireinject
// +build wireinject

// The build tag makes sure the stub is not built in the final build.

package main

import (
	"log/slog"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiconfig"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data"
	registrar "github.com/wuyuetianjian/kratos-template-for-all/internal/registry"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/server"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"

	"github.com/google/wire"
)

// wireApp init kratos application.
func wireApp(*conf.Server, *conf.Data, *conf.Registry, aiconfig.Seed, *slog.Logger) (*application, func(), error) {
	panic(wire.Build(registrar.ProviderSet, server.ProviderSet, biz.ProviderSet, service.ProviderSet, data.ProviderSet, aiProviderSet, newApp))
}

var aiProviderSet = wire.NewSet(aiconfig.NewCenter, newLiveAI)
