from wit_world import exports

from format_json import format_json


class Formatter(exports.Formatter):
    def format_json(self, source: bytes) -> bytes:
        return format_json(source)
