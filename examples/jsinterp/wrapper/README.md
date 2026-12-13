# Rebuild the embedded QuickJS wrapper

After editing [wrapper.js](wrapper.js) or [wrapper.wit](wrapper.wit), rebuild
and test `wrapper.wasm` from the repository root on Linux x86-64.

```bash
mise -E quickjs,p2 run rebuild-wrapper
```

To compare the embedded component with a temporary [Preview 3 build](../p3/README.md)
without replacing `wrapper.wasm`, run

```bash
mise -E quickjs run test-wrapper
```
