import json

from componentize_py_types import Err
from wit_world import exports


def check_depth(value, depth=0):
    if isinstance(value, (dict, list)):
        if depth >= 128:
            raise ValueError("JSON nesting exceeds 128 levels")
        for child in value.values() if isinstance(value, dict) else value:
            check_depth(child, depth + 1)


class Formatter(exports.Formatter):
    def format_json(self, source: bytes) -> bytes:
        try:
            value = json.loads(source.decode("utf-8"))
            check_depth(value)
            return (
                json.dumps(value, ensure_ascii=False, indent=2, allow_nan=False) + "\n"
            ).encode("utf-8")
        except (ValueError, RecursionError) as error:
            raise Err(str(error)) from None
