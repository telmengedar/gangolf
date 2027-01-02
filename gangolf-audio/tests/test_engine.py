import ctypes
from pathlib import Path

import pytest
import transcribe_cpp
from transcribe_cpp import BackendDevice, TranscribeError

from gangolf_audio import engine
from gangolf_audio.engine import choose_gpu, load_engine


def device(description: str, device_type: str, free: int = 0) -> BackendDevice:
    return BackendDevice(description, description, "vulkan", device_type, None, free, free)


INTEL = device("Intel Graphics", "igpu")
NVIDIA = device("NVIDIA RTX 4050", "gpu", 5_500_000_000)
NVIDIA_LOADED = device("NVIDIA RTX 4050", "gpu", 3_200_000_000)
CPU = device("CPU", "cpu")


class FakeModel:
    """A model that records where it was loaded."""

    def __init__(self, path: Path, backend: str = "auto", device: BackendDevice | None = None) -> None:
        self.place = device or backend
        self.device = NVIDIA_LOADED

    def vad_session(self) -> "FakeModel":
        return self

    def session(self, n_ctx: int) -> "FakeModel":
        self.context = n_ctx
        return self

    def run(self, samples: object) -> None:
        pass


class FullGpuModel(FakeModel):
    """A model whose first run on a GPU finds no memory."""

    def run(self, samples: object) -> None:
        raise TranscribeError("out of memory")


def install(monkeypatch: pytest.MonkeyPatch, devices: list[BackendDevice], model: type[FakeModel]) -> None:
    monkeypatch.setattr(transcribe_cpp, "backends", lambda: devices)
    monkeypatch.setattr(engine, "Model", model)


def test_choose_gpu_when_a_built_in_gpu_comes_first_returns_the_separate_one() -> None:
    assert choose_gpu([INTEL, NVIDIA, CPU]) is NVIDIA


def test_load_engine_when_only_a_built_in_gpu_exists_uses_the_cpu(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, [INTEL, CPU], FakeModel)
    monkeypatch.setattr(ctypes, "CDLL", lambda name: None)

    loaded = load_engine(Path("check"), Path("model"))

    assert loaded.session.place == "cpu"
    assert loaded.session.context == 4096
    assert loaded.device == "the CPU (Vulkan shows no separate GPU, check the graphics driver)"


def test_load_engine_when_the_vulkan_library_is_missing_names_the_package(monkeypatch: pytest.MonkeyPatch) -> None:
    def refuse(name: str) -> None:
        raise OSError(f"{name}: cannot open shared object file")

    install(monkeypatch, [CPU], FakeModel)
    monkeypatch.setattr(ctypes, "CDLL", refuse)

    loaded = load_engine(Path("check"), Path("model"))

    assert loaded.session.place == "cpu"
    assert loaded.device == "the CPU (the Vulkan library libvulkan.so.1 is missing, install the package libvulkan1)"


def test_load_engine_when_a_separate_gpu_exists_uses_it_and_names_the_memory(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, [INTEL, NVIDIA, CPU], FakeModel)

    loaded = load_engine(Path("check"), Path("model"))

    assert loaded.session.place is NVIDIA
    assert loaded.session.context == 4096
    assert loaded.speech_check.place == "cpu"
    assert loaded.device == "NVIDIA RTX 4050, free video memory 5.5 GB before loading, 3.2 GB after"


def test_load_engine_when_the_gpu_fails_uses_the_cpu_and_says_why(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, [NVIDIA, CPU], FullGpuModel)

    loaded = load_engine(Path("check"), Path("model"))

    assert loaded.session.place == "cpu"
    assert loaded.device == "the CPU (loading on NVIDIA RTX 4050 failed: out of memory)"
