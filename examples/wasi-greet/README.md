# wasi-greet example

Loads a component from disk, calls one of its exported `func(name: string) -> string`
functions and prints the result.

The host provides the full `wasi:cli/imports` world, with this process's
stdio, and an `example:people/people` host instance:

```wit
interface people {
  resource person {
    constructor();
    get-name: func() -> string;
  }
}
```

The guest’s `host-name` export reads the WASI monotonic clock, constructs a
person, calls `get-name`, and drops the handle. It returns `Alice`.

## Run

```sh
go run github.com/kjanat/wacogo/examples/wasi-greet <component.wasm> <name> [export]
```

`export` selects the function to call:

- `example:people/greet#greeting` (default): function `greeting` in the
  exported instance `example:people/greet`
- `iface#fn`: function `fn` in the exported instance `iface`
- `fn`: the top-level export `fn`

[`guest/greet.wat`](guest/greet.wat) is a guest that imports
`example:people/people` and returns `hello, <name>`. Build and run it with:

```sh
wasm-tools parse examples/wasi-greet/guest/greet.wat -o greet.wasm
go run github.com/kjanat/wacogo/examples/wasi-greet greet.wasm Bob
```

Expected: `hello, Bob`.

## Test

```sh
go test ./examples/wasi-greet
```
