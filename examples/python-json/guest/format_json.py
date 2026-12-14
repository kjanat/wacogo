import json

from componentize_py_types import Err


def check_depth(value, depth=0):
    if isinstance(value, (dict, list)):
        if depth >= 128:
            raise ValueError("JSON nesting exceeds 128 levels")
        for child in value.values() if isinstance(value, dict) else value:
            check_depth(child, depth + 1)


def format_json(source: bytes) -> bytes:
    try:
        value = json.loads(source.decode("utf-8"))
        check_depth(value)
        return (
            json.dumps(value, ensure_ascii=False, indent=2, allow_nan=False) + "\n"
        ).encode("utf-8")
    except (ValueError, RecursionError) as error:
        raise Err(str(error)) from None
