"""A speech engine for other processes, which keeps its shaders in the cache folder of the driver."""

import os
import signal
from pathlib import Path
from types import SimpleNamespace

GPU = SimpleNamespace(description="Test GPU", device_type="gpu", memory_free=4_000_000_000)


class TranscribeError(RuntimeError):
    """An error of the engine."""


class OutputTruncated(TranscribeError):
    """A text without an end."""


class Model:
    """A model that is also its own session."""

    def __init__(self, path: Path, **_: object) -> None:
        self.device = GPU
        self._runs = 0

    def session(self, **_: object) -> "Model":
        return self

    def vad_session(self) -> "Model":
        return self

    def run(self, samples: object, *, vocabulary: list[str] | None = None, **_: object) -> None:
        cache = Path(os.environ["__GL_SHADER_DISK_CACHE_PATH"])
        (cache / str(os.getpid())).write_bytes(bytes(2_000_000))
        self._runs += 1
        if len(list(cache.iterdir())) == 2 and self._runs > 20:
            if os.environ.get("TEST_END") == "killed":
                os.kill(os.getpid(), signal.SIGKILL)
            if os.environ.get("TEST_END") == "failed":
                raise TranscribeError("no memory")
        if vocabulary:
            raise OutputTruncated("SPOKEN")


BackendDevice = Result = Session = VadSession = object


def backends() -> list[SimpleNamespace]:
    """Return the devices of this computer."""
    return [GPU] if os.environ.get("TEST_GPU") else []


def set_log_callback(_: object) -> None:
    """Take no messages."""
