"""The API keys of the targets."""

import json
import os
import re
from pathlib import Path

from gangolf_audio.errors import ToolError

API_KEY = re.compile(r"[!-~]+")


class ApiKeys:
    """The file of API keys, which only the user can read."""

    def __init__(self, path: Path) -> None:
        self._path = path

    def read(self, target: str) -> str | None:
        """Return the API key of a target, or None if none is stored."""
        return self._read_all().get(target)

    def store(self, target: str, api_key: str) -> None:
        """Store or replace the API key of a target."""
        if not API_KEY.fullmatch(api_key):
            raise ToolError("this is not an API key, nothing was stored")
        api_keys = self._read_all() | {target: api_key}
        self._path.parent.mkdir(parents=True, exist_ok=True)
        partial = self._path.with_name(f"{self._path.name}.part")
        partial.unlink(missing_ok=True)
        with open(os.open(partial, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w", encoding="utf-8") as output:
            json.dump(api_keys, output)
        os.replace(partial, self._path)

    def _read_all(self) -> dict[str, str]:
        if not self._path.exists():
            return {}
        try:
            api_keys = json.loads(self._path.read_text(encoding="utf-8"))
        except ValueError:
            api_keys = None
        if not isinstance(api_keys, dict) or not all(
            isinstance(api_key, str) and API_KEY.fullmatch(api_key) for api_key in api_keys.values()
        ):
            raise ToolError(f"{self._path} is damaged, delete it and store the API keys again")
        return api_keys
