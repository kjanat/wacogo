# JavaScript interpreter example

Run a JavaScript file in QuickJS from Go. The host embeds a Preview 2
component, connects its WASI imports to the host, and makes the script
available read-only at `/script.js`. It then calls
[`eval-path`](wrapper/wit/wrapper.wit).

## Run

From the repository root, run [answer.js](answer.js) to wait for a timer
and print `42` without network access.

```sh
go run github.com/kjanat/wacogo/examples/jsinterp examples/jsinterp/answer.js
```

[script.js](script.js) also shows how to use `fetch`.

```sh
go run github.com/kjanat/wacogo/examples/jsinterp examples/jsinterp/script.js
```

A thrown exception during evaluation fails the command. Writing to stderr
leaves the exit status alone. Exceptions in timer callbacks can be logged
without failing evaluation. The fetch example catches network errors and
prints them to stderr.

## Test

```sh
go test ./examples/jsinterp
```

Set `JSINTERP_WRAPPER` to a rebuilt component to run the CLI with it and test
it alongside the embedded wrapper. Use `go test -count=1` after rebuilding. See [rebuilding the wrapper](wrapper/)
and the [Preview 3 integration test](p3/).
