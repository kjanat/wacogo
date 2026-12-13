# wacogo

Actionlint's maintained fork of [partite-ai/wacogo](https://github.com/partite-ai/wacogo), including the ownership, lifting-budget, table-accounting and generated-decoder fixes in upstream PRs #13 through #16, plus the resource identity checks, parse limits and compiled-component cleanup from upstream PR #23. Import `github.com/kjanat/wacogo` directly. This fork uses `github.com/kjanat/go-modules` for the repaired WIT loader and publishes under its own module path and version tags.

`CallRaw` write/read callbacks return `error`. A failed argument writer stops
guest execution; a failed result reader skips post-return and poisons the
instance. Regenerate existing Go bindings with this version's `wacogo-witgen`
before compiling against that API. The component's WIT contract is unchanged.

Use `WithResourceTypeImport(name, lender, export)` for imported resource types;
the old `WithTypeImport` entry point has been replaced. `WithParseLimits` bounds
parsing and the number of instances a component would create. The fork retains
`WithLiftLimits` for its byte and value budgets.

Call `Component.Close(ctx)` when its compiled code is no longer needed. Existing
instances stay usable, but new instantiation, including of exported core modules,
requires an open component. Closing the engine still releases all remaining code.
An instantiation already in progress may finish or fail when it needs code
released by `Close`.

An ascribed instance export and its underlying instance share a lifetime.
Closing either closes both views. Closing a consumer leaves its imported
providers open. Closing an ascribed re-export of an imported provider closes
that provider itself.

A WebAssembly Component Model (MVP) runtime for Go, built on [wazero].

Wacogo loads component-model binaries, validates them, and instantiates
them with full cross-component linking. Components implemented in Go
plug into wasm consumers exactly as if they were loaded from a `.wasm`
file.

## Status

Experimental. The component-model MVP type surface works end-to-end —
all primitives, `string`, `list`, `tuple`, `option`, `result`, `record`,
`variant`, `enum`, `flags`, and `resource` (with constructor, methods,
statics, and optional `Drop`) — plus cross-component adapter linking and
`CheckInstantiation` subtype rigor.

For a component with `async func`, `stream<T>` or `future<T>`, construct the
engine with `wacogo.WithAsync()`. Use `wacogo.WithAsyncThreads()` if the
guest also uses cooperative thread operations. Both options are experimental.
[Async components](docs/async.md) covers scheduling, the supported WASI
Preview 3 imports and the [QuickJS integration test](examples/jsinterp/p3/).

The runtime does not yet support `error-context`. Binding generation has
additional [WIT restrictions](cmd/wacogo-witgen/README.md#not-yet-supported).

## Install

```sh
go get github.com/kjanat/wacogo
```

Requires Go 1.27 or later.

---

## Use case 1: run a `.wasm` component

Use this path when you have a pre-built component (compiled from Rust,
Go, Python, etc.) and want to call its exports from Go.

```go
import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/kjanat/wacogo"
    "github.com/kjanat/wacogo/wasi"
)

func main() {
    ctx := context.Background()
    e := wacogo.NewEngine(ctx)
    defer e.Close(ctx)

    // Pre-built wasi:cli + wasi:http host imports plumbed to this process.
    w, err := wasi.NewWorld(ctx, e, &wasi.Config{
        Args:   os.Args[1:],
        Stdin:  os.Stdin, // The world starts reading immediately and closes stdin on teardown.
        Stdout: os.Stdout,
        Stderr: os.Stderr,
    })
    if err != nil {
        log.Fatal(err)
    }
    defer w.Close(ctx)

    f, err := os.Open("component.wasm")
    if err != nil {
        log.Fatal(err)
    }
    defer f.Close()

    comp, err := e.LoadComponent(ctx, f)
    if err != nil {
        log.Fatal(err)
    }

    inst, err := comp.Instantiate(ctx, w.Imports()...)
    if err != nil {
        log.Fatal(err)
    }
    defer inst.Close(ctx)

    out, err := inst.ExportedFunc("greet").Call(ctx, wacogo.ValString("world"))
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(string(out[0].(wacogo.ValString)))
}
```

A component with no imports can be instantiated as `comp.Instantiate(ctx)`.
For exports nested inside an interface, use
`inst.ExportedInstance("ns:pkg/iface").ExportedFunc("name")`. To wire
individual imports manually, use `wacogo.WithInstanceImport`,
`wacogo.WithFuncImport`, `wacogo.WithModuleImport`,
`wacogo.WithComponentImport`, or `wacogo.WithResourceTypeImport`.

Runnable demo: [`examples/wasi-greet/`](examples/wasi-greet/).

---

## Use case 2: implement a component in Go (`wacogo-witgen`)

Use this path when you want to provide a WIT-described interface in Go
and have wasm components import it.

`wacogo-witgen` reads a `.wit` file and emits Go bindings: a Go
interface for you to implement, and a `Factory` that produces a
`*host.ComponentInstance` ready to plug in as an instance import.

### Install the generator

```sh
go install github.com/kjanat/wacogo/cmd/wacogo-witgen@latest
```

### Generate bindings

For a WIT file like:

```wit
package example:demo;

interface calc {
    add: func(a: u32, b: u32) -> u32;
}

world arith {
    export calc;
}
```

run:

```sh
wacogo-witgen generate \
  -w example:demo/arith \
  -o ./gen \
  -p github.com/x/y/gen \
  ./calculator.wit
```

This is also a good fit for `go:generate`:

```go
//go:generate go run github.com/kjanat/wacogo/cmd/wacogo-witgen generate -w example:demo/arith -o ./gen -p github.com/x/y/gen ./calculator.wit
```

### Implement and wire it in

```go
import (
    "context"

    "github.com/kjanat/wacogo"
    "github.com/x/y/gen/example/demo/calc"
)

type myCalc struct{}

func (myCalc) Add(ctx context.Context, a, b uint32) (uint32, error)      { return a + b, nil }
func (myCalc) Subtract(ctx context.Context, a, b uint32) (uint32, error) { return a - b, nil }
func (myCalc) Multiply(ctx context.Context, a, b uint32) (uint32, error) { return a * b, nil }

ctx := context.Background()
e := wacogo.NewEngine(ctx)
defer e.Close(ctx)

fac, err := calc.NewFactory(ctx, e)
// ... handle err ...
defer fac.Close(ctx)

hostInst, err := fac.NewInstance(ctx, myCalc{}, nil)
// ... handle err ...
defer hostInst.Close(ctx)

// Wire hostInst into a wasm consumer as an instance import:
//   comp.Instantiate(ctx, wacogo.WithInstanceImport("example:demo/calc", hostInst.Core()))
```

See [`cmd/wacogo-witgen/README.md`](cmd/wacogo-witgen/README.md) for the
full CLI reference, the WIT-to-Go type mapping, resources, cross-package
dependencies, and the `<R>` / `<R>Impl` patterns.

---

## Examples

| Directory                                          | Description                                                                       |
| -------------------------------------------------- | --------------------------------------------------------------------------------- |
| [`examples/wasi-greet/`](examples/wasi-greet/)     | Run a `.wasm` component with the full WASI 0.2 world.                             |
| [`examples/jsinterp/`](examples/jsinterp/)         | Embed a JavaScript interpreter component.                                         |
| [`examples/calculator/`](examples/calculator/)     | Implement a WIT interface in Go and call it from a wasm consumer.                 |
| [`examples/host-imports/`](examples/host-imports/) | Two Go-implemented components wired together with cross-package resource sharing. |

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for package layout, the
build / test / regenerate-fixtures workflow, and coding guidelines.

[wazero]: https://github.com/tetratelabs/wazero
