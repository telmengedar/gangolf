import ctypes
from pathlib import Path

import numpy
import pytest
import transcribe_cpp
from transcribe_cpp import BackendDevice, OutputTruncated, TranscribeError

from gangolf_audio import engine
from gangolf_audio.engine import choose_gpu, load_engine

NAMES = ["Gangolf"]
SECOND = 16_000


def ignore(done: int, lengths: int) -> None:
    """Take no progress."""


def device(description: str, device_type: str, free: int = 0) -> BackendDevice:
    return BackendDevice(description, description, "vulkan", device_type, None, free, free)


INTEL = device("Intel Graphics", "igpu")
NVIDIA = device("NVIDIA RTX 4050", "gpu", 5_500_000_000)
NVIDIA_LOADED = device("NVIDIA RTX 4050", "gpu", 3_200_000_000)
CPU = device("CPU", "cpu")


class FakeModel:
    """A model that records where it was loaded and what it ran, and answers with what it heard."""

    def __init__(self, path: Path, backend: str = "auto", device: BackendDevice | None = None) -> None:
        self.place = device or backend
        self.device = NVIDIA_LOADED
        self.runs: list[tuple[int, bool, str | None]] = []

    def vad_session(self) -> "FakeModel":
        return self

    def session(self, n_ctx: int) -> "FakeModel":
        self.context = n_ctx
        return self

    def run(self, samples: numpy.ndarray, *, vocabulary: list[str], language: str | None = None) -> numpy.ndarray:
        self.runs.append((len(samples), bool(vocabulary), language))
        return samples


class FullGpuModel(FakeModel):
    """A model whose first run on a GPU finds no memory."""

    def run(self, samples: numpy.ndarray, *, vocabulary: list[str], language: str | None = None) -> numpy.ndarray:
        raise TranscribeError("out of memory")


class SmallGpuModel(FakeModel):
    """A model that finds memory on a GPU for recordings of up to half a minute."""

    def run(self, samples: numpy.ndarray, *, vocabulary: list[str], language: str | None = None) -> numpy.ndarray:
        if len(samples) > 30 * SECOND:
            raise TranscribeError("out of memory")
        return super().run(samples, vocabulary=vocabulary, language=language)


class EndlessModel(FakeModel):
    """A model whose text has no end."""

    def run(self, samples: numpy.ndarray, *, vocabulary: list[str], language: str | None = None) -> numpy.ndarray:
        super().run(samples, vocabulary=vocabulary, language=language)
        raise OutputTruncated("no end")


class Models:
    """Creates models of one kind and remembers them."""

    def __init__(self, kind: type[FakeModel]) -> None:
        self._kind = kind
        self.created: list[FakeModel] = []

    def __call__(self, *arguments: object, **options: object) -> FakeModel:
        self.created.append(self._kind(*arguments, **options))
        return self.created[-1]


def install(monkeypatch: pytest.MonkeyPatch, devices: list[BackendDevice], kind: type[FakeModel]) -> Models:
    models = Models(kind)
    monkeypatch.setattr(transcribe_cpp, "backends", lambda: devices)
    monkeypatch.setattr(engine, "Model", models)
    return models


def test_choose_gpu_when_a_built_in_gpu_comes_first_returns_the_separate_one() -> None:
    assert choose_gpu([INTEL, NVIDIA, CPU]) is NVIDIA


def test_load_engine_when_only_a_built_in_gpu_exists_uses_the_cpu(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, [INTEL, CPU], FakeModel)
    monkeypatch.setattr(ctypes, "CDLL", lambda name: None)

    loaded = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore)

    assert loaded.session.place == "cpu"
    assert loaded.session.context == 4096
    assert loaded.device == "the CPU (Vulkan shows no separate GPU, check the graphics driver)"


def test_load_engine_when_the_vulkan_library_is_missing_names_the_package(monkeypatch: pytest.MonkeyPatch) -> None:
    def refuse(name: str) -> None:
        raise OSError(f"{name}: cannot open shared object file")

    install(monkeypatch, [CPU], FakeModel)
    monkeypatch.setattr(ctypes, "CDLL", refuse)

    loaded = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore)

    assert loaded.session.place == "cpu"
    assert loaded.device == "the CPU (the Vulkan library libvulkan.so.1 is missing, install the package libvulkan1)"


def test_load_engine_when_a_separate_gpu_exists_uses_it_and_names_the_memory(monkeypatch: pytest.MonkeyPatch) -> None:
    models = install(monkeypatch, [INTEL, NVIDIA, CPU], FakeModel)

    loaded = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore)

    speech_check, gpu_model = models.created
    assert gpu_model.place is NVIDIA
    assert gpu_model.context == 4096
    assert speech_check.place == "cpu"
    assert loaded.device == "NVIDIA RTX 4050, free video memory 5.5 GB before loading, 3.2 GB after"


def test_load_engine_when_the_gpu_fails_uses_the_cpu_and_says_why(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, [NVIDIA, CPU], FullGpuModel)

    loaded = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore)

    assert loaded.session.place == "cpu"
    assert loaded.device == "the CPU (loading on NVIDIA RTX 4050 failed: out of memory)"


def test_load_engine_when_only_long_recordings_find_no_memory_stays_on_the_gpu(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    models = install(monkeypatch, [NVIDIA, CPU], SmallGpuModel)

    loaded = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore)

    assert models.created[1].runs[-2:] == [(5 * SECOND, True, None), (5 * SECOND, False, None)]
    assert loaded.device.startswith("NVIDIA RTX 4050, free video memory")


def test_load_engine_when_silence_gives_a_text_without_an_end_stays_on_the_gpu(monkeypatch: pytest.MonkeyPatch) -> None:
    models = install(monkeypatch, [NVIDIA, CPU], EndlessModel)

    loaded = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore)

    assert models.created[1].runs
    assert loaded.device.startswith("NVIDIA RTX 4050, free video memory")


def test_load_engine_when_there_are_no_names_prepares_each_length_once(monkeypatch: pytest.MonkeyPatch) -> None:
    models = install(monkeypatch, [NVIDIA, CPU], FakeModel)

    load_engine(Path("check"), Path("model"), [], "auto", ignore)

    assert models.created[1].runs == [
        (seconds * SECOND, False, None) for seconds in (5, 10, 20, 30, 60, 90, 120)
    ]


def test_load_engine_when_a_length_is_prepared_reports_it_at_once(monkeypatch: pytest.MonkeyPatch) -> None:
    models = install(monkeypatch, [NVIDIA, CPU], FakeModel)
    steps = []

    def report(done: int, lengths: int) -> None:
        steps.append((done, lengths, len(models.created[1].runs)))

    load_engine(Path("check"), Path("model"), NAMES, "auto", report)

    assert steps == [(done, 7, 2 * done) for done in range(1, 8)]


@pytest.mark.parametrize("language", ["auto", "de"])
@pytest.mark.parametrize(
    ("seconds", "filled"), [(0.3, 5), (5, 5), (5.1, 10), (17.94, 20), (29, 30), (31, 60), (61, 90), (120, 120)]
)
def test_run_when_the_model_is_on_the_gpu_uses_only_lengths_that_ran_before(
    seconds: float, filled: int, language: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    models = install(monkeypatch, [NVIDIA, CPU], FakeModel)
    session = load_engine(Path("check"), Path("model"), NAMES, language, ignore).session
    gpu_model = models.created[1]
    prepared = set(gpu_model.runs)
    gpu_model.runs.clear()
    samples = numpy.ones(round(seconds * SECOND), numpy.float32)

    forced = None if language == "auto" else language
    heard = session.run(samples, language=forced, vocabulary=NAMES)
    session.run(samples, language=forced, vocabulary=[])

    assert gpu_model.runs == [(filled * SECOND, True, forced), (filled * SECOND, False, forced)]
    assert set(gpu_model.runs) <= prepared
    assert numpy.array_equal(heard[:len(samples)], samples)
    assert not heard[len(samples):].any()


def test_run_when_a_recording_is_longer_than_every_prepared_length_keeps_it_whole(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    install(monkeypatch, [NVIDIA, CPU], FakeModel)
    session = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore).session

    assert len(session.run(numpy.ones(121 * SECOND, numpy.float32), vocabulary=NAMES)) == 121 * SECOND


def test_run_when_the_model_is_on_the_cpu_adds_no_silence(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, [INTEL, CPU], FakeModel)
    session = load_engine(Path("check"), Path("model"), NAMES, "auto", ignore).session

    assert len(session.run(numpy.ones(SECOND, numpy.float32), vocabulary=NAMES)) == SECOND
