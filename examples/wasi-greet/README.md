# wasi-greet example

Loads a component from disk, calls one of its exported `func(name: string) -> string`
functions and prints the result.

The host provides the full `wasi:cli/imports` world, with this process's
stdio, and an `example:people/people` host instance:

```wit
interface people {
  resource person {
    get-name: func() -> string;
  }
}
```

`person.get-name` always returns `Alice`.

## Run

```sh
go run github.com/kjanat/wacogo/examples/wasi-greet <component.wasm> <name> [export]
```

`export` selects the function to call:

- `example:people/greet#greeting` (default): function `greeting` in the
  exported instance `example:people/greet`
- `iface#fn`: function `fn` in the exported instance `iface`
- `fn`: the top-level export `fn`

The repository has no prebuilt guest component. `main_test.go` builds one
from WAT that imports `example:people/people` and returns `hello, <name>`.

## Test

```sh
go test ./examples/wasi-greet
```
