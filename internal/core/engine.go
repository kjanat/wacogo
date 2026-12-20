package core

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/kjanat/wacogo/internal/canon"
	"github.com/kjanat/wacogo/wasmparser"
	"github.com/kjanat/wazero"
	"github.com/kjanat/wazero/api"
	"github.com/kjanat/wazero/experimental"
)

// ErrEngineClosed is returned by Engine operations attempted after Close.
var ErrEngineClosed = errors.New("engine is closed")

// EngineOption configures an Engine at construction time.
type EngineOption func(*engineConfig)

type engineConfig struct {
	asyncThreads                 bool
	runtimeConfig                wazero.RuntimeConfig
	runtimeConfigOptionWasPassed bool
	liftLimits                   canon.LiftLimits
	parseLimits                  wasmparser.ParseLimits
	mapTypes                     bool
	async                        bool
}

type LiftLimits = canon.LiftLimits

var ErrLiftLimit = canon.ErrLiftLimit

// WithLiftLimits configures per-call canonical lifting budgets. Zero fields
// are unlimited. CallRaw/generated results are preflighted before decoding;
// allocations beyond the declared representation remain the caller's responsibility.
func WithLiftLimits(limits LiftLimits) EngineOption {
	return func(c *engineConfig) { c.liftLimits = limits }
}

// WithRuntimeConfig overrides the wazero RuntimeConfig NewEngine builds the
// engine's runtime with. If unset, NewEngine uses DefaultRuntimeConfig.
// NewEngineWithRuntimeConfig panics on this option.
func WithRuntimeConfig(cfg wazero.RuntimeConfig) EngineOption {
	return func(c *engineConfig) { c.runtimeConfig, c.runtimeConfigOptionWasPassed = cfg, true }
}

// ParseLimits bounds component parsing and instantiation counts.
type ParseLimits = wasmparser.ParseLimits

// Unlimited disables a parse limit.
const Unlimited = wasmparser.Unlimited

// WithParseLimits sets the parser limits. Zero fields retain their defaults.
func WithParseLimits(limits ParseLimits) EngineOption {
	return func(c *engineConfig) { c.parseLimits = limits }
}

var ErrInstanceLimitExceeded = wasmparser.ErrInstanceLimitExceeded

// WithMapTypes accepts components that use the map<K, V> value type.
func WithMapTypes() EngineOption {
	return func(c *engineConfig) { c.mapTypes = true }
}

// WithAsync enables the asynchronous component model, including future and
// stream types and the asynchronous canonical ABI.
func WithAsync() EngineOption {
	return func(c *engineConfig) { c.async = true }
}

// Engine owns the wazero runtime and is the entry point for loading components.
type Engine struct {
	runtime     wazero.Runtime
	canonHost   *canon.Host
	features    wasmparser.FeatureSet
	closed      atomic.Bool
	liftLimits  canon.LiftLimits
	parseLimits wasmparser.ParseLimits

	lifecycleMu     sync.Mutex
	runtimeClosed   bool
	tableModules    map[uint64]*accountedModule
	nextTableModule uint64

	// Each real guest instance owns one scheduler. Its exported views share
	// that state. A parked cross-instance call may retain table reservations
	// even after its originating public call has finished.
	schedulers map[*canon.AsyncState]struct{}
	asyncCalls uint64
}

// DefaultRuntimeCoreFeatures is the wazero core feature set DefaultRuntimeConfig enables.
const DefaultRuntimeCoreFeatures = api.CoreFeaturesV2 | experimental.CoreFeaturesExtendedConst

// DefaultRuntimeConfig returns the runtime settings used by NewEngine.
func DefaultRuntimeConfig() wazero.RuntimeConfig {
	return wazero.NewRuntimeConfig().WithCoreFeatures(DefaultRuntimeCoreFeatures)
}

// NewEngine creates a new Engine with the given options.
func NewEngine(ctx context.Context, opts ...EngineOption) *Engine {
	cfg := collectEngineOptions(opts)
	runtimeConfig := cfg.runtimeConfig
	if runtimeConfig == nil {
		runtimeConfig = DefaultRuntimeConfig()
	}
	return newEngineOnRuntimeConfig(ctx, runtimeConfig, cfg)
}

// NewEngineWithRuntimeConfig creates an Engine on runtimeConfig. It panics on
// a nil runtimeConfig or a WithRuntimeConfig option.
func NewEngineWithRuntimeConfig(ctx context.Context, runtimeConfig wazero.RuntimeConfig, opts ...EngineOption) *Engine {
	if runtimeConfig == nil {
		panic("wacogo: NewEngineWithRuntimeConfig requires a non-nil wazero.RuntimeConfig")
	}
	cfg := collectEngineOptions(opts)
	if cfg.runtimeConfigOptionWasPassed {
		panic("wacogo: NewEngineWithRuntimeConfig takes its wazero.RuntimeConfig as a parameter and rejects the WithRuntimeConfig option")
	}
	return newEngineOnRuntimeConfig(ctx, runtimeConfig, cfg)
}

func collectEngineOptions(opts []EngineOption) *engineConfig {
	cfg := &engineConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

// Any call path to wazero.NewRuntimeConfig links the wazero compiler into the program.
func newEngineOnRuntimeConfig(ctx context.Context, runtimeConfig wazero.RuntimeConfig, cfg *engineConfig) *Engine {
	rt := wazero.NewRuntimeWithConfig(ctx, runtimeConfig)
	features := wasmparser.DefaultFeatures()
	if cfg.asyncThreads {
		features[wasmparser.FeatureThreads] = struct{}{}
	}
	if cfg.async {
		features[wasmparser.FeatureAsync] = struct{}{}
	}
	if cfg.mapTypes {
		features[wasmparser.FeatureMap] = struct{}{}
	}
	return &Engine{
		runtime:     rt,
		canonHost:   canon.NewHost(rt),
		features:    features,
		liftLimits:  cfg.liftLimits,
		parseLimits: cfg.parseLimits,
	}
}

// Close releases resources held by the engine and rejects further loading or
// instantiation. Reentrant and repeated calls are no-ops. Callbacks may call
// Close synchronously; reservations acquired or already being torn down by an
// in-flight callback are released when that operation unwinds.
func (e *Engine) Close(ctx context.Context) error {
	e.lifecycleMu.Lock()
	if !e.closed.CompareAndSwap(false, true) {
		e.lifecycleMu.Unlock()
		return nil
	}
	schedulers := e.takeSchedulersLocked()
	e.lifecycleMu.Unlock()
	closeSchedulers(schedulers)
	runtimeErr := e.runtime.Close(ctx)
	e.lifecycleMu.Lock()
	e.runtimeClosed = true
	ids := make([]uint64, 0, len(e.tableModules))
	for id := range e.tableModules {
		if m := e.tableModules[id]; m.phase != moduleClosing && m.owner.activeOperations == 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	modules := make([]*accountedModule, 0, len(ids))
	for _, id := range ids {
		modules = append(modules, e.tableModules[id])
	}
	e.lifecycleMu.Unlock()
	errs := []error{runtimeErr, e.canonHost.Close(ctx)}
	for _, module := range slices.Backward(modules) {
		if err := module.refund(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) newScheduler() (*canon.AsyncState, error) {
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	if e.closed.Load() {
		return nil, ErrEngineClosed
	}
	if e.schedulers == nil {
		e.schedulers = make(map[*canon.AsyncState]struct{})
	}
	s := new(canon.AsyncState)
	e.schedulers[s] = struct{}{}
	return s, nil
}

// An in-flight callback may itself close the engine. Stop continuations
// only after the last external entry unwinds. Transfers may be suspended
// on another instance's queue and must not prevent this cleanup.
func (e *Engine) takeSchedulersLocked() map[*canon.AsyncState]struct{} {
	if !e.closed.Load() || e.asyncCalls != 0 {
		return nil
	}
	states := e.schedulers
	e.schedulers = nil
	return states
}

// Stopping a continuation can run arbitrary defers and finish transfers.
// Never hold lifecycleMu across it.
func closeSchedulers(states map[*canon.AsyncState]struct{}) {
	for s := range states {
		s.Close()
	}
}

// IsClosed reports whether the engine has been closed.
func (e *Engine) IsClosed() bool { return e.closed.Load() }

// WazeroRuntime returns the engine's wazero runtime. A package-level
// function (not a method) so the host-internal accessor doesn't promote
// onto the public wacogo.Engine wrapper via embedding.
func WazeroRuntime(e *Engine) wazero.Runtime { return e.runtime }

// EngineLiftLimits exposes immutable engine policy to the host package.
func EngineLiftLimits(e *Engine) LiftLimits { return e.liftLimits }

// Features returns the engine's parser feature set. Package-level
// function (not a method) for the same reason as WazeroRuntime.
func Features(e *Engine) wasmparser.FeatureSet { return e.features }

// WithAsyncThreads additionally enables cooperative Component Model threads.
func WithAsyncThreads() EngineOption {
	return func(c *engineConfig) { c.async = true; c.asyncThreads = true }
}
