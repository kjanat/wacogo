from wit.exports.example import python_json_v0_1 as exports

from format_json import format_json


@exports.formatter.guest
class Formatter(exports.Formatter):
    async def format_json(self, source: bytes) -> bytes:
        return format_json(source)
