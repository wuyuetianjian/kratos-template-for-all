package service

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
	"golang.org/x/sync/errgroup"
)

type AIRuntime struct {
	Models        *modelcenter.Center
	Chat          *agent.Center
	Agent         *agent.Runtime
	Authorization *authorization.Center
	Knowledge     *knowledge.Center
	Retrieval     *knowledge.Retrieval
	Connectors    *connector.Manager

	lifetime context.Context
	cancel   context.CancelFunc
}

type LiveAI struct {
	current  atomic.Pointer[AIRuntime]
	build    func(*conf.AI) (*AIRuntime, error)
	refresh  func(context.Context) error
	interval time.Duration
	logger   *slog.Logger

	wake chan struct{}
	stop context.CancelFunc
	done chan struct{}
}

func NewLiveAI(initial *AIRuntime, build func(*conf.AI) (*AIRuntime, error), refresh func(context.Context) error,
	interval time.Duration, logger *slog.Logger,
) *LiveAI {
	m := &LiveAI{build: build, refresh: refresh, interval: interval, logger: logger, wake: make(chan struct{}, 1)}
	m.activate(initial)
	return m
}

// Prepare builds a candidate independently of active requests and workers.
func (m *LiveAI) Prepare(cfg *conf.AI) (func(), error) {
	next, err := m.build(cfg)
	if err != nil {
		return nil, err
	}
	return func() { m.activate(next) }, nil
}

func (m *LiveAI) activate(next *AIRuntime) {
	next.lifetime, next.cancel = context.WithCancel(context.Background())
	if previous := m.current.Swap(next); previous != nil {
		previous.cancel()
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

type pinnedAIRuntimeKey struct{}

func (m *LiveAI) Runtime(ctx context.Context) *AIRuntime {
	if ctx != nil {
		if active, ok := ctx.Value(pinnedAIRuntimeKey{}).(*AIRuntime); ok {
			return active
		}
	}
	return m.current.Load()
}

func bindAIRuntime(ctx context.Context, runtime *AIRuntime) (context.Context, func()) {
	call, cancel := context.WithCancel(context.WithValue(ctx, pinnedAIRuntimeKey{}, runtime))
	stop := context.AfterFunc(runtime.lifetime, cancel)
	if runtime.lifetime.Err() != nil {
		cancel()
	}
	return call, func() {
		stop()
		cancel()
	}
}

// BindPinnedAIRuntime transfers the authenticated snapshot to a streaming connection.
func BindPinnedAIRuntime(ctx, authenticated context.Context) (context.Context, func()) {
	if runtime, ok := authenticated.Value(pinnedAIRuntimeKey{}).(*AIRuntime); ok {
		return bindAIRuntime(ctx, runtime)
	}
	return ctx, func() {}
}

func (m *LiveAI) Pin(ctx context.Context) (context.Context, func()) {
	return bindAIRuntime(ctx, m.Runtime(ctx))
}

func (m *LiveAI) Middleware() middleware.Middleware {
	return func(next middleware.Handler) middleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			tr, ok := transport.FromServerContext(ctx)
			if !ok {
				return next(ctx, request)
			}
			operation := tr.Operation()
			// Updating settings must keep its own context alive across activation.
			if strings.HasPrefix(operation, "/agent.v1.AIRuntimeSettingsService/") ||
				(!strings.HasPrefix(operation, "/agent.v1.") && !strings.HasPrefix(operation, "/knowledge.v1.")) {
				return next(ctx, request)
			}
			call, cancel := m.Pin(ctx)
			defer cancel()
			return next(call, request)
		}
	}
}

func (m *LiveAI) Start(ctx context.Context) error {
	worker, stop := context.WithCancel(context.WithoutCancel(ctx))
	m.stop, m.done = stop, make(chan struct{})
	go m.run(worker)
	return nil
}

func (m *LiveAI) Stop(ctx context.Context) error {
	m.Runtime(nil).cancel()
	if m.stop == nil {
		return nil
	}
	m.stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.done:
		return nil
	}
}

func (m *LiveAI) run(ctx context.Context) {
	defer close(m.done)
	var refresh <-chan time.Time
	if m.interval > 0 && m.refresh != nil {
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		refresh = ticker.C
	}
	var workers *AIRuntime
	defer func() {
		if workers != nil {
			stopAIWorkers(workers)
		}
	}()
	for ctx.Err() == nil {
		if next := m.Runtime(nil); workers != next {
			if workers != nil {
				stopAIWorkers(workers)
				workers = nil
			}
			if ctx.Err() != nil {
				return
			}
			workers = m.Runtime(nil)
			for _, start := range []func(context.Context) error{workers.Knowledge.Start, workers.Retrieval.Start, workers.Connectors.Start} {
				if err := start(workers.lifetime); err != nil && m.logger != nil {
					m.logger.Error("AI worker start failed", "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-refresh:
			call, cancel := context.WithTimeout(ctx, m.interval)
			err := m.refresh(call)
			cancel()
			if err != nil && ctx.Err() == nil && m.logger != nil {
				m.logger.Warn("AI settings refresh deferred")
			}
		}
	}
}

func stopAIWorkers(runtime *AIRuntime) {
	// The workers cancel their own contexts and finish or release outstanding leases.
	var waiting errgroup.Group
	for _, stop := range []func(context.Context) error{runtime.Knowledge.Stop, runtime.Retrieval.Stop, runtime.Connectors.Stop} {
		waiting.Go(func() error { return stop(context.Background()) })
	}
	_ = waiting.Wait()
}
