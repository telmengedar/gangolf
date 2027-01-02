"""Waiting times of the model on this computer, measured with silence."""

import multiprocessing
import os
import time
from collections.abc import Callable
from contextlib import suppress
from importlib.metadata import version
from pathlib import Path
from tempfile import TemporaryDirectory

import numpy
import transcribe_cpp
from transcribe_cpp import Model, OutputTruncated

from gangolf_audio.audio import MODEL_RATE
from gangolf_audio.display import Display
from gangolf_audio.engine import CONTEXT_TOKENS, Engine, choose_gpu, load_engine
from gangolf_audio.errors import ToolError

RECORDING_SECONDS = (2, 3.14, 4, 4.9, 6, 8.02, 9, 13, 17.94, 30)
PAUSE_SECONDS = 60
DRIVER = Path("/proc/driver/nvidia/version")
CACHE_SETTING = "__GL_SHADER_DISK_CACHE_PATH"


def measure(
    speech_check: Path,
    model: Path,
    names: list[str],
    report: Path,
    display: Display,
    pause_seconds: float = PAUSE_SECONDS,
) -> None:
    """Measure the model with and without preparation, and write the times to a file."""
    driver = DRIVER.read_text(encoding="utf-8").splitlines()[0] if DRIVER.exists() else "no NVIDIA driver"
    lines = [f"Engine {version('transcribe-cpp')}, {model.name}, {len(names)} names", driver]
    with TemporaryDirectory() as first_cache, TemporaryDirectory() as second_cache:
        for title, start, cache in (
            ("without preparation, empty shader cache", _load_unprepared, first_cache),
            ("start of the tool, empty shader cache", load_engine, second_cache),
            ("start of the tool, filled shader cache", load_engine, second_cache),
        ):
            display.measuring(title)
            os.environ[CACHE_SETTING] = cache
            with multiprocessing.get_context("spawn").Pool(1) as process:
                times = process.apply(_measure_start, (start, speech_check, model, names, pause_seconds))
            written = sum(path.stat().st_size for path in Path(cache).rglob("*") if path.is_file())
            lines += ["", title, *times, f"shader cache: {written / 10**6:.1f} MB"]
    report.write_text("\n".join(lines) + "\n", encoding="utf-8")


def _load_unprepared(speech_check: Path, model: Path, names: list[str]) -> Engine:
    transcribe_cpp.set_log_callback(None)
    gpu = choose_gpu(transcribe_cpp.backends())
    if gpu is None:
        raise ToolError("Vulkan shows no separate GPU, there is nothing to measure")
    session = Model(model, device=gpu).session(n_ctx=CONTEXT_TOKENS)
    with suppress(OutputTruncated):
        session.run(numpy.zeros(MODEL_RATE, numpy.float32))
    return Engine(Model(speech_check, backend="cpu").vad_session(), session, gpu.description)


def _measure_start(
    start: Callable[[Path, Path, list[str]], Engine],
    speech_check: Path,
    model: Path,
    names: list[str],
    pause_seconds: float,
) -> list[str]:
    started = time.monotonic()
    engine = start(speech_check, model, names)
    lines = [engine.device, f"ready after {time.monotonic() - started:.1f} s"]

    def line(seconds: float) -> str:
        samples = numpy.zeros(round(seconds * MODEL_RATE), numpy.float32)
        began = time.monotonic()
        for vocabulary in (names, []):
            with suppress(OutputTruncated):
                engine.session.run(samples, vocabulary=vocabulary)
        return f"{time.monotonic() - began:.1f} s"

    lines += [f"{seconds} s of audio: first {line(seconds)}, again {line(seconds)}" for seconds in RECORDING_SECONDS]
    time.sleep(pause_seconds)
    return [*lines, f"after a pause of {pause_seconds} s: {line(RECORDING_SECONDS[0])}"]
