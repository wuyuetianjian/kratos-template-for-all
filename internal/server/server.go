package server

import (
	"github.com/google/wire"
)

// ProviderSet is server providers.
var ProviderSet = wire.NewSet(NewMetrics, NewTracing, NewOriginPolicy, NewGRPCServer, NewHTTPServer)
