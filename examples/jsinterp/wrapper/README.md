# Rebuild the embedded QuickJS wrapper

After editing [wrapper.js](wrapper.js) or [wrapper.wit](wit/wrapper.wit), rebuild
and test `wrapper.wasm` from the repository root on Linux x86-64.

```bash
mise -E quickjs,p2 run rebuild-wrapper
```

To compare the embedded component with a temporary [Preview 3 build](../p3/README.md)
without replacing `wrapper.wasm`, run

```bash
mise -E quickjs run test-wrapper
```

`test-wrapper` reuses `.tmp/quickjs-sync.wasm` until a build input changes.

Both tasks forward extra arguments to `go test`, for example
`mise -E quickjs run test-wrapper -run TestRun_ScriptThrows`.
