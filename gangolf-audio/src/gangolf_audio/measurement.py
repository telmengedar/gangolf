"""Waiting times of the model on this computer, measured with silence."""

import multiprocessing
import os
import time
from collections.abc import Callable
from concurrent.futures import ProcessPoolExecutor
from concurrent.futures.process import BrokenProcessPool
from contextlib import suppress
from functools import partial
from importlib.metadata import version
from pathlib import Path
from tempfile import TemporaryDirectory

import numpy
import transcribe_cpp
from transcribe_cpp import Model, OutputTruncated, TranscribeError

from gangolf_audio.audio import MODEL_RATE
from gangolf_audio.config import forced_language
from gangolf_audio.display import Display
from gangolf_audio.engine import CONTEXT_TOKENS, Engine, choose_gpu, load_engine
from gangolf_audio.errors import ToolError
from gangolf_audio.names import vocabularies

RECORDING_SECONDS = (2, 3.14, 4, 4.9, 6, 8.02, 9, 13, 17.94, 30)
PAUSE_SECONDS = 60
DRIVER = Path("/proc/driver/nvidia/version")
CACHE_SETTING = "__GL_SHADER_DISK_CACHE_PATH"


def measure(
    speech_check: Path,
    model: Path,
    names: list[str],
    language: str,
    report: Path,
    display: Display,
    pause_seconds: float = PAUSE_SECONDS,
) -> None:
    """Measure the model with and without preparation, and write each time to a file at once."""
    driver = DRIVER.read_text(encoding="utf-8").splitlines()[0] if DRIVER.exists() else "no NVIDIA driver"
    engine = f"Engine {version('transcribe-cpp')}, {model.name}, {len(names)} names, language {language}"
    report.write_text(f"{engine}\n{driver}\n", encoding="utf-8")
    prepare = partial(load_engine, progress=display.prepared)
    with TemporaryDirectory() as first_cache, TemporaryDirectory() as second_cache:
        for title, start, cache in (
            ("without preparation, empty shader cache", _load_unprepared, first_cache),
            ("start of the tool, empty shader cache", prepare, second_cache),
            ("start of the tool, filled shader cache", prepare, second_cache),
        ):
            display.measuring(title)
            os.environ[CACHE_SETTING] = cache
            _add(report, f"\n{title}")
            arguments = (start, speech_check, model, names, language, report, display, pause_seconds)
            with ProcessPoolExecutor(1, multiprocessing.get_context("spawn")) as process:
                try:
                    process.submit(_measure_start, *arguments).result()
                except (BrokenProcessPool, TranscribeError) as error:
                    _add(report, f"ENDED EARLY: {error}")
                    display.measuring_ended_early(title)
            written = sum(path.stat().st_size for path in Path(cache).rglob("*") if path.is_file())
            _add(report, f"shader cache: {written / 10**6:.1f} MB")


def _add(report: Path, line: str) -> None:
    with report.open("a", encoding="utf-8") as file:
        file.write(f"{line}\n")


def _load_unprepared(speech_check: Path, model: Path, names: list[str], language: str) -> Engine:
    transcribe_cpp.set_log_callback(None)
    gpu = choose_gpu(transcribe_cpp.backends())
    if gpu is None:
        raise ToolError("Vulkan shows no separate GPU, there is nothing to measure")
    session = Model(model, device=gpu).session(n_ctx=CONTEXT_TOKENS)
    with suppress(OutputTruncated):
        session.run(numpy.zeros(MODEL_RATE, numpy.float32))
    return Engine(Model(speech_check, backend="cpu").vad_session(), session, gpu.description)


def _measure_start(
    start: Callable[[Path, Path, list[str], str], Engine],
    speech_check: Path,
    model: Path,
    names: list[str],
    language: str,
    report: Path,
    display: Display,
    pause_seconds: float,
) -> None:
    started = time.monotonic()
    engine = start(speech_check, model, names, language)
    _add(report, f"{engine.device}\nready after {time.monotonic() - started:.1f} s")

    def line(seconds: float) -> str:
        samples = numpy.zeros(round(seconds * MODEL_RATE), numpy.float32)
        began = time.monotonic()
        for vocabulary in vocabularies(names):
            with suppress(OutputTruncated):
                engine.session.run(samples, language=forced_language(language), vocabulary=vocabulary)
        return f"{time.monotonic() - began:.1f} s"

    for seconds in RECORDING_SECONDS:
        _add(report, f"{seconds} s of audio: first {line(seconds)}, again {line(seconds)}")
    display.pausing(pause_seconds)
    time.sleep(pause_seconds)
    _add(report, f"after a pause of {pause_seconds} s: {line(RECORDING_SECONDS[0])}")
