# Run JavaScript with QuickJS

From the repository root, run the [sample script](script.js) with the embedded
Preview 2 component.

```sh
go run ./examples/jsinterp examples/jsinterp/script.js
```

The script prints a greeting, waits for a timer, then fetches a response from
httpbin.org. To run your own code offline, pass a local file instead.

```sh
echo 'console.log(await Promise.resolve(42))' > /tmp/answer.js
go run ./examples/jsinterp /tmp/answer.js
# 42
```

The host makes the file available read-only at `/script.js` and calls
[`eval-path`](wrapper/wrapper.wit). To try [Preview 3](p3/), set
`JSINTERP_WRAPPER` to the path of the rebuilt component.

The CLI exits with an error when the wrapper reports `Error evaluating code:`.
Exceptions in later timer callbacks can still leave the exit status at zero.
