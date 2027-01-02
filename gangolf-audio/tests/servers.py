import json
import threading
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from dataclasses import dataclass
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

Answer = int | bytes | dict | Callable[[], int | dict]


@dataclass(frozen=True)
class Request:
    """A request as it arrived."""

    method: str
    path: str
    authorization: str
    content_type: str
    message: dict | None


class MessageServer(ThreadingHTTPServer):
    """A local message API that records requests and gives each the next answer: a status, an account, or raw bytes."""

    def __init__(self, answers: list[Answer]) -> None:
        super().__init__(("127.0.0.1", 0), _Handler)
        self.answers = answers
        self.requests: list[Request] = []

    @property
    def address(self) -> str:
        """The address for the settings."""
        return f"http://127.0.0.1:{self.server_port}/api"


class _Handler(BaseHTTPRequestHandler):
    server: MessageServer

    def do_GET(self) -> None:
        self._answer(None)

    def do_POST(self) -> None:
        self._answer(json.loads(self.rfile.read(int(self.headers["Content-Length"]))))

    def _answer(self, message: dict | None) -> None:
        self.server.requests.append(
            Request(self.command, self.path, self.headers["Authorization"], self.headers["Content-Type"], message)
        )
        answer = self.server.answers.pop(0)
        if isinstance(answer, bytes):
            self.wfile.write(answer)
            self.close_connection = True
            return
        if callable(answer):
            answer = answer()
        content = b"answer of the server"
        if isinstance(answer, dict):
            content = json.dumps(answer).encode()
            answer = 200
        self.send_response(answer)
        self.send_header("Location", "/api/elsewhere")
        self.end_headers()
        self.wfile.write(content)

    def log_message(self, *_: object) -> None:
        pass


@contextmanager
def message_server(*answers: Answer) -> Iterator[MessageServer]:
    """Run a local message API."""
    with MessageServer(list(answers)) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            yield server
        finally:
            server.shutdown()
