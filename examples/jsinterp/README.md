# JavaScript interpreter example

Runs a JavaScript file inside a QuickJS wrapper component from Go.

The host embeds [`wrapper/wrapper.wasm`](wrapper/), wires up the `wasi:cli`
and `wasi:http` imports with this process's stdio, and exposes the script
read-only at `/script.js`. The wrapper exports `eval-path` (see
[`wrapper/wrapper.wit`](wrapper/wrapper.wit)), which imports and runs that
module.

The embedded component uses Preview 2. To run a newly built Preview 3
wrapper, set `JSINTERP_WRAPPER` to its absolute path. Both versions use
the same `eval-path` call. See [the Preview 3 integration test](p3/) for an
async export, timers, and HTTP requests with a local test client.

## Files

- `main.go`: the host, which loads the wrapper and calls `eval-path`
- `main_test.go`: runs scripts through the embedded wrapper, and through a
  rebuilt one when `JSINTERP_WRAPPER` names its path
- `script.js`: sample script with timers, a promise and a `fetch` of
  `https://httpbin.org/get`
- `wrapper/`: the wrapper's JavaScript, WIT, component and build steps

## Run

```sh
go run github.com/kjanat/wacogo/examples/jsinterp examples/jsinterp/script.js
```

Expected output starts with:

```
hello, world!
1 + 2 = 3
This is printed immediately
This is printed after a 1 ms delay
This is printed immediately after awaiting the promise
```

The last step prints the httpbin response or logs a fetch error if the service
is unavailable. The CLI treats the wrapper's `Error evaluating code:` diagnostic
on stderr as failure. Exceptions in later timer callbacks can appear without
that prefix and may leave the exit status unchanged.

## Test

```sh
go test -count=1 ./examples/jsinterp
```
