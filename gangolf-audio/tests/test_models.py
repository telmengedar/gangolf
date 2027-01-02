import hashlib
import threading
from collections.abc import Iterator
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest

from gangolf_audio.errors import ToolError
from gangolf_audio.models import ModelFile, ModelStore

CONTENT = b"model" * 1000
ADDRESS_PATH = "/maker/model/resolve/revision-1/model.gguf"


@pytest.fixture
def address() -> Iterator[str]:
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            self.send_response(200 if self.path == ADDRESS_PATH else 404)
            self.end_headers()
            self.wfile.write(CONTENT)

        def log_message(self, *_: object) -> None:
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        yield f"http://127.0.0.1:{server.server_port}"
        server.shutdown()


def model_file(name: str = "model.gguf", sha256: str = hashlib.sha256(CONTENT).hexdigest()) -> ModelFile:
    return ModelFile("maker/model", "revision-1", name, len(CONTENT), sha256)


def test_fetch_when_missing_downloads_and_shows_progress(address: str, tmp_path: Path) -> None:
    progress: list[tuple[str, int, int]] = []

    path = ModelStore(tmp_path / "models", address, lambda *step: progress.append(step)).fetch(model_file())

    assert path.read_bytes() == CONTENT
    assert progress[-1] == ("model.gguf", len(CONTENT), len(CONTENT))
    assert list(path.parent.iterdir()) == [path]


def test_fetch_when_the_download_runs_has_no_file_at_the_final_path(address: str, tmp_path: Path) -> None:
    files: list[list[str]] = []

    def look(*_: object) -> None:
        files.append([path.name for path in tmp_path.iterdir()])

    ModelStore(tmp_path, address, look).fetch(model_file())

    assert files == [["model.gguf.part"]]


def test_fetch_when_the_hash_is_wrong_is_refused_and_leaves_no_file(address: str, tmp_path: Path) -> None:
    progress: list[tuple[str, int, int]] = []

    with pytest.raises(ToolError, match="wrong SHA-256"):
        ModelStore(tmp_path, address, lambda *step: progress.append(step)).fetch(model_file(sha256="0" * 64))

    assert progress
    assert list(tmp_path.iterdir()) == []


def test_fetch_when_the_server_refuses_reports_the_file(address: str, tmp_path: Path) -> None:
    with pytest.raises(ToolError, match="download of other.gguf failed: HTTP Error 404"):
        ModelStore(tmp_path, address, lambda *_: None).fetch(model_file(name="other.gguf"))

    assert list(tmp_path.iterdir()) == []


def test_fetch_when_present_does_not_download(tmp_path: Path) -> None:
    (tmp_path / "model.gguf").write_bytes(b"here")

    path = ModelStore(tmp_path, "http://127.0.0.1:1", lambda *_: None).fetch(model_file())

    assert path.read_bytes() == b"here"
