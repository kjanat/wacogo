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
