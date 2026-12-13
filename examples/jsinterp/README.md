# Run JavaScript with QuickJS

From the repository root, run the [sample script](script.js) with the embedded
Preview 2 component.

```sh
go run ./examples/jsinterp examples/jsinterp/script.js
```

The script prints a greeting, waits for a timer, then fetches a response from
httpbin.org. For an offline example, run [answer.js](answer.js). It waits
for a timer and prints `42`.

```sh
go run ./examples/jsinterp examples/jsinterp/answer.js
```

The host makes the file available read-only at `/script.js` and calls
[`eval-path`](wrapper/wit/wrapper.wit). To try [Preview 3](p3/), set
`JSINTERP_WRAPPER` to the path of the rebuilt component.

A thrown exception fails the command. Writing to stderr does not.
Exceptions in later timer callbacks can still leave the exit status at zero.
