# Call a Wasm component from Go

Build the [guest](guest/greet.wat) from the repository root and pass it a name.

```sh
wasm-tools parse examples/wasi-greet/guest/greet.wat -o greet.wasm
go run ./examples/wasi-greet greet.wasm Bob
# hello, Bob
```

Select `host-name` to get the name from the Go host instead.

```sh
go run ./examples/wasi-greet greet.wasm Bob host-name
# Alice
```

For another component, pass its path, a name and a string-to-string export.
Use `fn` for a top-level function or `iface#fn` for an interface member.
The default is `example:people/greet#greeting`.
