# Format JSON with Python

Build the [Python formatter](guest/formatter.py) with Python 3.12 from the repository root.
The Go host reads JSON from stdin and prints the formatted result.

```sh
python -m venv .venv
.venv/bin/python -m pip install -r examples/python-json/requirements.txt
.venv/bin/componentize-py -d examples/python-json/guest/formatter.wit -w json-formatter \
  componentize --stub-wasi -p examples/python-json/guest formatter -o /tmp/python-json.wasm
```

```sh
printf '%s\n' '{"name":"café","valid":true}' \
  | go run ./examples/python-json /tmp/python-json.wasm
# {
#   "name": "café",
#   "valid": true
# }

PYTHON_JSON_COMPONENT=/tmp/python-json.wasm go test -count=1 -v ./examples/python-json
```

Python keeps the last value for duplicate keys and may round decimals.
Input is limited to 1 MiB and 128 levels of nesting.

## Python on WASIp3

The [async guest](p3/async_formatter.py) uses componentize-py 0.26.0 without
WASI stubs. The synchronous example above stays on 0.23.0. Both use the same
formatter and test cases for output bytes and WIT errors.

```sh
mise run build-python-p3
wasm-tools component wit target/python-json/p3.wasm
PYTHON_JSON_P3_COMPONENT="$PWD/target/python-json/p3.wasm" \
  go test -count=1 -v ./examples/python-json -run '^TestPythonJSONPreview3$'
```

The component exports `format-json: async func(source: list<u8>) -> result<list<u8>, string>`.
Its CLI, clocks, filesystem, sockets and random imports all use WASI 0.3.0.
It also imports `componentize-py:init/types`.

`WithAsync()` loads the component. Instantiation with `NewPreview3World` stops
at `wasi:sockets/types@0.3.0`, which lacks `[method]tcp-socket.get-is-listening`
([#58](https://github.com/kjanat/wacogo/issues/58)). The test skips on that
specific error. The async formatter has yet to run on this host.
