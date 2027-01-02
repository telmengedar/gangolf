"""The speech engine on the best device."""

import ctypes
from dataclasses import dataclass
from pathlib import Path

import numpy
import transcribe_cpp
from transcribe_cpp import BackendDevice, Model, Session, TranscribeError, VadSession

from gangolf_audio.audio import MODEL_RATE

CONTEXT_TOKENS = 4096
GIGABYTE = 10**9
VULKAN_LIBRARY = "libvulkan.so.1"


@dataclass(frozen=True)
class Engine:
    """The loaded speech check and model, and where the model runs."""

    speech_check: VadSession
    session: Session
    device: str


def choose_gpu(devices: list[BackendDevice]) -> BackendDevice | None:
    """Return the separate GPU, never the built-in one."""
    return next((device for device in devices if device.device_type == "gpu"), None)


def load_engine(speech_check: Path, model: Path) -> Engine:
    """Load the speech check on the CPU and the model on the separate GPU, else on the CPU."""
    transcribe_cpp.set_log_callback(None)
    check = Model(speech_check, backend="cpu").vad_session()
    gpu = choose_gpu(transcribe_cpp.backends())
    if gpu is None:
        return Engine(check, _open_on_cpu(model), f"the CPU ({_missing_gpu_reason()})")
    try:
        session, free = _open_on_gpu(model, gpu)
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


def _open_on_gpu(path: Path, gpu: BackendDevice) -> tuple[Session, int]:
    model = Model(path, device=gpu)
    session = model.session(n_ctx=CONTEXT_TOKENS)
    session.run(numpy.zeros(MODEL_RATE, numpy.float32))
    return session, model.device.memory_free
