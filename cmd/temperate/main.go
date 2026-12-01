package main

import (
	"flag"
	"log/slog"
	"os"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiconfig"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"

	"github.com/go-kratos/kratos/contrib/otel/v3/tracing"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/log"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

// go build -ldflags "-X main.Version=x.y.z"
var (
	// Name is the name of the compiled software.
	Name = "temperate"
	// Version is the version of the compiled software.
	Version string
	// flagconf is the config flag.
	flagconf   string
	aiRecovery bool

	id, _ = os.Hostname()
)

func init() {
	flag.BoolVar(&aiRecovery, "ai-recovery", false, "disable active AI features without changing database settings")
	flag.StringVar(&flagconf, "conf", "../../configs", "config path, eg: -conf config.yaml")
}

type application struct {
	*kratos.App
}

func newApp(logger *slog.Logger, registrar registry.Registrar, _ *data.Data, gs *grpc.Server, hs *http.Server, ai *service.LiveAI) *application {
	opts := []kratos.Option{
		kratos.ID(id),
		kratos.Name(Name),
		kratos.Version(Version),
		kratos.Metadata(map[string]string{}),
		kratos.Logger(logger),
		kratos.BeforeStart(ai.Start),
		kratos.BeforeStop(ai.Stop),
		kratos.Server(
			gs,
			hs,
		),
	}
	if registrar != nil {
		opts = append(opts, kratos.Registrar(registrar))
	}
	return &application{App: kratos.New(opts...)}
}

func main() {
	flag.Parse()
	logger := log.NewLogger(
		slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			AddSource: true,
			Level:     slog.LevelInfo,
		}),
		log.WithExtractor(tracing.TraceAttrs),
	).With(
		slog.String("service.id", id),
		slog.String("service.name", Name),
		slog.String("service.version", Version),
	)
	log.SetDefault(logger)
	bc, c, err := loadBootstrap(flagconf, logger)
	if err != nil {
		panic(err)
	}
	defer c.Close()

	app, cleanup, err := wireApp(bc.Server, bc.Data, bc.Registry, aiconfig.Seed{AI: bc.Ai, Recovery: aiRecovery}, logger)
	if err != nil {
		panic(err)
	}
	defer cleanup()

	if aiRecovery {
		logger.Warn("AI recovery mode is active")
	}

	// start and wait for stop signal
	if err := app.Run(); err != nil {
		panic(err)
	}
}
