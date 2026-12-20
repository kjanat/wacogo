package wacogo

import (
	"github.com/kjanat/wacogo/internal/core"
	"github.com/kjanat/wazero"
)

// LiftLimits bounds Func.Call, CallRaw/generated results, and host arguments.
// Zero fields are unlimited. Limits reset independently for every invocation.
type LiftLimits = core.LiftLimits

// ErrLiftLimit reports exhausted canonical lifting budgets.
var ErrLiftLimit = core.ErrLiftLimit

// WithLiftLimits sets canonical lifting budgets before host allocation.
// Host arguments and CallRaw results, including existing generated bindings, are
// preflighted before decoding with conservative charges for generated Go layouts.
// Custom callback allocations beyond the declared representation are not measured.
func WithLiftLimits(limits LiftLimits) EngineOption {
	return core.WithLiftLimits(limits)
}

// DefaultRuntimeCoreFeatures is the wazero core feature set of
// DefaultRuntimeConfig: CoreFeaturesV2 and the extended-const proposal.
// Enable it on a config built for NewEngineWithRuntimeConfig, as in
// wazero.NewRuntimeConfigInterpreter().WithCoreFeatures(wacogo.DefaultRuntimeCoreFeatures).
const DefaultRuntimeCoreFeatures = core.DefaultRuntimeCoreFeatures

// DefaultRuntimeConfig returns the engine defaults for use with WithRuntimeConfig.
func DefaultRuntimeConfig() wazero.RuntimeConfig {
	return core.DefaultRuntimeConfig()
}

// WithRuntimeConfig overrides the wazero RuntimeConfig NewEngine builds the
// engine's runtime with. If unset, NewEngine uses DefaultRuntimeConfig.
// NewEngineWithRuntimeConfig panics on this option.
func WithRuntimeConfig(cfg wazero.RuntimeConfig) EngineOption {
	return core.WithRuntimeConfig(cfg)
}

// ErrComponentClosed is returned by (*Component).Instantiate after Close.
var ErrComponentClosed = core.ErrComponentClosed

// ParseLimits bounds what LoadComponent accepts. A zero field means the default
// given for it, and Unlimited means no limit.
type ParseLimits = core.ParseLimits

// Unlimited is the ParseLimits value for a limit that is not enforced.
const Unlimited = core.Unlimited

// WithParseLimits sets the limits components are loaded with. Fields left at
// zero keep their defaults.
func WithParseLimits(limits ParseLimits) EngineOption {
	return core.WithParseLimits(limits)
}

// WithMapTypes accepts components that use the map<K, V> value type. A map
// value crosses the Go boundary as a *ValList of two-field records, the key
// in field "0" and the value in field "1", in the order the component wrote
// them.
func WithMapTypes() EngineOption {
	return core.WithMapTypes()
}

// ErrInstanceLimitExceeded is wrapped by the error LoadComponent reports when
// one instantiation of a component would create more instances than ParseLimits
// allows.
var ErrInstanceLimitExceeded = core.ErrInstanceLimitExceeded

// WithFuncImport satisfies a named func import with the given *ExportedFunc.
func WithFuncImport(name string, f *ExportedFunc) InstantiateOption {
	return core.WithFuncImport(name, f)
}

// WithInstanceImport satisfies a named instance import with the given *ComponentInstance.
func WithInstanceImport(name string, i *ComponentInstance) InstantiateOption {
	return core.WithInstanceImport(name, i)
}

// WithModuleImport satisfies a named core module import with the given *CompiledModule.
func WithModuleImport(name string, m *CompiledModule) InstantiateOption {
	return core.WithModuleImport(name, m)
}

// WithComponentImport satisfies a named component import with the given *Component.
func WithComponentImport(name string, c *Component) InstantiateOption {
	return core.WithComponentImport(name, c)
}

// WithResourceTypeImport satisfies a named resource type import with the
// resource that lender exports under the given name.
func WithResourceTypeImport(name string, lender *ComponentInstance, export string) InstantiateOption {
	return core.WithResourceTypeImport(name, lender, export)
}

// WithAsync enables experimental Component Model async functions, futures,
// streams and canonical concurrency operations. A single instance must still
// be driven by one caller at a time.
func WithAsync() EngineOption { return core.WithAsync() }

// WithAsyncThreads enables WithAsync and experimental cooperative component
// threads. The scheduler serializes guest execution and preserves each
// suspended worker's stack and context. Thread creation may return the ABI
// failure sentinel at 1,024 registered threads per component instance.
// Core shared-memory threads and 64-bit thread arguments are unsupported.
func WithAsyncThreads() EngineOption { return core.WithAsyncThreads() }
