"""The speech engine on the best device."""

import ctypes
from collections.abc import Callable
from contextlib import suppress
from dataclasses import dataclass
from pathlib import Path

import numpy
import transcribe_cpp
from transcribe_cpp import BackendDevice, Model, OutputTruncated, Result, Session, TranscribeError, VadSession

from gangolf_audio.audio import MODEL_RATE
from gangolf_audio.config import forced_language
from gangolf_audio.names import vocabularies

CONTEXT_TOKENS = 4096
PREPARED_SECONDS = (5, 10, 20, 30, 60, 90, 120)
GIGABYTE = 10**9
VULKAN_LIBRARY = "libvulkan.so.1"


class PreparedSession:
    """A session that fills recordings up with silence to a few lengths, which it runs once at the start."""

    def __init__(
        self, session: Session, names: list[str], language: str | None, progress: Callable[[int, int], None]
    ) -> None:
        self._session = session
        try:
            for done, seconds in enumerate(PREPARED_SECONDS, 1):
                self._prepare(seconds, names, language)
                progress(done, len(PREPARED_SECONDS))
        except TranscribeError:
            self._prepare(PREPARED_SECONDS[0], names, language)

    def run(self, samples: numpy.ndarray, *, language: str | None = None, vocabulary: list[str]) -> Result:
        """Transcribe one recording."""
        lengths = (seconds * MODEL_RATE for seconds in PREPARED_SECONDS)
        length = next((length for length in lengths if length >= len(samples)), len(samples))
        filled = numpy.pad(samples, (0, length - len(samples)))
        return self._session.run(filled, language=language, vocabulary=vocabulary)

    def _prepare(self, seconds: int, names: list[str], language: str | None) -> None:
        for vocabulary in vocabularies(names):
            with suppress(OutputTruncated):
                self.run(numpy.zeros(seconds * MODEL_RATE, numpy.float32), language=language, vocabulary=vocabulary)


@dataclass(frozen=True)
class Engine:
    """The loaded speech check and model, and where the model runs."""

    speech_check: VadSession
    session: Session | PreparedSession
    device: str


def choose_gpu(devices: list[BackendDevice]) -> BackendDevice | None:
    """Return the separate GPU, never the built-in one."""
    return next((device for device in devices if device.device_type == "gpu"), None)


def load_engine(
    speech_check: Path, model: Path, names: list[str], language: str, progress: Callable[[int, int], None]
) -> Engine:
    """Load the speech check on the CPU and the model on the separate GPU, else on the CPU."""
    transcribe_cpp.set_log_callback(None)
    check = Model(speech_check, backend="cpu").vad_session()
    gpu = choose_gpu(transcribe_cpp.backends())
    if gpu is None:
        return Engine(check, _open_on_cpu(model), f"the CPU ({_missing_gpu_reason()})")
    try:
        session, free = _prepare_on_gpu(model, gpu, names, forced_language(language), progress)
    except TranscribeError as error:
        return Engine(check, _open_on_cpu(model), f"the CPU (loading on {gpu.description} failed: {error})")
    memory = f"{gpu.memory_free / GIGABYTE:.1f} GB before loading, {free / GIGABYTE:.1f} GB after"
    return Engine(check, session, f"{gpu.description}, free video memory {memory}")


def _missing_gpu_reason() -> str:
    try:
        ctypes.CDLL(VULKAN_LIBRARY)
    except OSError:
        return f"the Vulkan library {VULKAN_LIBRARY} is missing, install the package libvulkan1"
    return "Vulkan shows no separate GPU, check the graphics driver"


def _open_on_cpu(path: Path) -> Session:
    return Model(path, backend="cpu").session(n_ctx=CONTEXT_TOKENS)


def _prepare_on_gpu(
    path: Path,
    gpu: BackendDevice,
    names: list[str],
    language: str | None,
    progress: Callable[[int, int], None],
) -> tuple[PreparedSession, int]:
    model = Model(path, device=gpu)
    session = PreparedSession(model.session(n_ctx=CONTEXT_TOKENS), names, language, progress)
    return session, model.device.memory_free
