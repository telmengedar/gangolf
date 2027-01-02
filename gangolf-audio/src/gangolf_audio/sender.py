"""Sending of lines to their targets."""

import fcntl
import http.client
import json
import os
from collections.abc import Iterator
from contextlib import closing, contextmanager, suppress
from datetime import datetime
from pathlib import Path
from urllib.parse import urlsplit

from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.config import Target
from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError

CONNECT_SECONDS = 5
ANSWER_SECONDS = 35
SPOKEN_NOTE = "(Spoken on stream, may contain recognition errors.)"


class Sender:
    """Sends each line once and keeps it in a folder until its target has confirmed it."""

    def __init__(self, api_keys: ApiKeys, unsent: Path, display: Display) -> None:
        self._api_keys = api_keys
        self._unsent = unsent
        self._display = display

    def waiting(self) -> list[Path]:
        """Return the files of the unsent lines, oldest first."""
        return sorted(self._unsent.glob("*.json"))

    def send(self, target: Target, text: str) -> None:
        """Send one new line."""
        with self._lock():
            path = self._unsent / f"{datetime.now():%Y%m%d-%H%M%S-%f}.json"
            partial = path.with_suffix(".part")
            partial.write_text(json.dumps({"target": target.name, "text": text}, ensure_ascii=False), encoding="utf-8")
            os.replace(partial, path)
            self._deliver(target, text, path)

    def resend(self, targets: list[Target]) -> None:
        """Send every unsent line once more, except those that another process finishes trying meanwhile."""
        by_name = {target.name: target for target in targets}
        for path, tried in [(path, _last_try(path)) for path in self.waiting()]:
            with self._lock():
                if tried is None or _last_try(path) != tried:
                    continue
                try:
                    name, text = _read_line(path)
                except FileNotFoundError:
                    continue
                except ToolError as error:
                    self._display.failed(path.name, error)
                    continue
                self._display.resending(name, text)
                if name in by_name:
                    self._deliver(by_name[name], text, path)
                else:
                    self._display.not_sent(name, "no such target in the settings")

    def _deliver(self, target: Target, text: str, path: Path) -> None:
        api_key = self._api_keys.read(target.name)
        if api_key is None:
            self._display.not_sent(target.name, "no API key")
            return
        address = urlsplit(target.address)
        connect = http.client.HTTPSConnection if address.scheme == "https" else http.client.HTTPConnection
        with closing(connect(address.netloc, timeout=CONNECT_SECONDS)) as connection:
            try:
                connection.connect()
            except OSError:
                self._display.not_sent(target.name, "server not reached")
                return
            connection.sock.settimeout(ANSWER_SECONDS)
            route, message = _message(target, text)
            headers = {"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"}
            try:
                connection.request("POST", address.path.rstrip("/") + route, json.dumps(message), headers)
                status = connection.getresponse().status
            except (OSError, http.client.HTTPException):
                status = None
        with suppress(FileNotFoundError):
            os.utime(path)
        if status is None:
            self._display.unclear(target.name, "connection broke before the answer")
        elif 200 <= status < 300:
            path.unlink(missing_ok=True)
            self._display.sent(target.name)
        elif status >= 500:
            self._display.unclear(target.name, f"HTTP {status}")
        else:
            self._display.not_sent(target.name, f"HTTP {status}")

    @contextmanager
    def _lock(self) -> Iterator[None]:
        self._unsent.mkdir(parents=True, exist_ok=True)
        folder = os.open(self._unsent, os.O_RDONLY)
        try:
            fcntl.flock(folder, fcntl.LOCK_EX)
            yield
        finally:
            os.close(folder)


def _last_try(path: Path) -> int | None:
    try:
        return path.stat().st_mtime_ns
    except FileNotFoundError:
        return None


def _read_line(path: Path) -> tuple[str, str]:
    try:
        line = json.loads(path.read_text(encoding="utf-8"))
    except ValueError:
        line = None
    match line:
        case {"target": str(name), "text": str(text)}:
            return name, text
    raise ToolError(f"{path} is damaged, delete it")


def _message(target: Target, text: str) -> tuple[str, dict]:
    if target.kind == "gangolf":
        return "/v3/messages", {
            "service": "localhost",
            "channel": "host",
            "user": {"service": "localhost", "serviceId": "host", "name": "Rugenforth"},
            "chunks": [{"type": "text", "data": text}],
        }
    return "/messages", {
        "recipientId": target.recipient,
        "subject": target.subject,
        "body": f"{text}\n\n{SPOKEN_NOTE}",
    }
