import sys
import threading
import time
from collections.abc import Callable
from pathlib import Path

import numpy
import pytest

from gangolf_audio.audio import read_wav
from gangolf_audio.config import Configuration, Target
from gangolf_audio.display import Display
from gangolf_audio.live import Live
from gangolf_audio.transcriber import Transcription

RATE = 48_000
BLOCK = 480
SELENE = Target("Selene", "F8")


class FakeKeys:
    """Keys pressed by the test."""

    def listen(self, pressed: Callable[[Target], None], released: Callable[[Target], None]) -> None:
        self.pressed = pressed
        self.released = released


class LoudnessTranscriber:
    """A transcriber that hears nothing in silence, fails on very loud audio and else tells the length."""

    def transcribe(self, samples: numpy.ndarray) -> Transcription | None:
        if samples.max() > 0.9:
            raise RuntimeError("out of memory")
        return Transcription(f"{len(samples)} samples", "en", 0.5) if samples.max() > 0.1 else None


class FakePortAudio:
    """The library state, which refuses the named starts and cannot be ended while it is not running."""

    def __init__(self, stream: type, refused_starts: set[int]) -> None:
        device = {"index": 0, "name": "Desk microphone", "max_input_channels": 1, "default_samplerate": float(RATE)}
        self.InputStream = stream
        self.PortAudioError = OSError
        self.query_devices = lambda kind=None: device
        self.starts = 0
        self._initialized = 1
        self._refused_starts = refused_starts

    def _terminate(self) -> None:
        if not self._initialized:
            raise OSError("PortAudio not initialized")
        self._initialized -= 1

    def _initialize(self) -> None:
        self.starts += 1
        if self.starts in self._refused_starts:
            raise OSError("Error initializing PortAudio")
        self._initialized += 1


def install_microphone(
    monkeypatch: pytest.MonkeyPatch, keys: FakeKeys, takes: list[float], refused_starts: set[int]
) -> FakePortAudio:
    """Install a microphone that records one take for each opening, falls silent, and ends the tool after the last."""
    remaining = iter(takes)

    class Stream:
        def __init__(self, callback: Callable, **_: object) -> None:
            self.samplerate = float(RATE)
            self._callback = callback
            self._loudness = next(remaining, None)
            if self._loudness is None:
                raise KeyboardInterrupt

        def start(self) -> None:
            threading.Thread(target=self._play, daemon=True).start()

        def close(self) -> None:
            pass

        def _play(self) -> None:
            time.sleep(0.3)
            self._hear(50)
            keys.pressed(SELENE)
            self._hear(100)
            keys.released(SELENE)
            self._hear(50)

        def _hear(self, blocks: int) -> None:
            for _ in range(blocks):
                self._callback(numpy.full((BLOCK, 1), self._loudness, numpy.float32), BLOCK, None, None)

    library = FakePortAudio(Stream, refused_starts)
    monkeypatch.setitem(sys.modules, "sounddevice", library)
    return library


def run(
    monkeypatch: pytest.MonkeyPatch, takes: list[float], keep: bool, recordings: Path, refused_starts: set[int]
) -> FakePortAudio:
    keys = FakeKeys()
    library = install_microphone(monkeypatch, keys, takes, refused_starts)
    configuration = Configuration("qwen3-asr-1.7b", "auto", [], "", keep, [SELENE])
    with pytest.raises(KeyboardInterrupt):
        Live(configuration, LoudnessTranscriber(), Display(), recordings).run(keys)
    return library


def test_run_when_keeping_is_off_shows_the_text_and_writes_no_file(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    run(monkeypatch, [0.5], False, tmp_path / "recordings", set())

    assert capsys.readouterr().out.splitlines() == [
        "Microphone: Desk microphone",
        "Ready. Hold F8 for Selene. Ctrl+C ends.",
        "REC → Selene",
        "transcribing → Selene",
        "Selene: 23200 samples (en, 0.5 s)",
        "microphone lost, trying to open it again",
    ]
    assert list(tmp_path.iterdir()) == []


def test_run_when_keeping_is_on_writes_one_file_for_each_recording_and_survives_failures(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    run(monkeypatch, [0.5, 0.0, 0.99], True, tmp_path, set())

    lines = capsys.readouterr().out.splitlines()
    assert lines[0] == f"Recordings are being kept in {tmp_path}"
    assert [line for line in lines if line.startswith("Selene: ")] == [
        "Selene: 23200 samples (en, 0.5 s)",
        "Selene: no speech",
        "Selene: FAILED, out of memory",
    ]
    assert lines.count("microphone lost, trying to open it again") == 3
    assert lines.count("Microphone: Desk microphone") == 3
    files = sorted(tmp_path.iterdir())
    assert all(file.name.endswith("-Selene.wav") for file in files)
    assert [round(float(read_wav(file).max()), 2) for file in files] == [0.5, 0.0, 0.99]


def test_run_when_portaudio_does_not_restart_tries_again(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    library = run(monkeypatch, [0.5, 0.5], False, tmp_path, {2})

    assert library.starts == 4
    lines = capsys.readouterr().out.splitlines()
    assert lines.count("Selene: 23200 samples (en, 0.5 s)") == 2
    assert lines.count("Microphone: Desk microphone") == 2
