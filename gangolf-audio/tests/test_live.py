import sys
import threading
import time
from collections.abc import Callable
from pathlib import Path

import numpy
import pytest

from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.audio import read_wav
from gangolf_audio.config import Configuration, Target
from gangolf_audio.display import Display
from gangolf_audio.live import LOST_SECONDS, Live
from gangolf_audio.sender import Sender
from gangolf_audio.transcriber import Transcription
from servers import Request, message_server

RATE = 48_000
BLOCK = 480


class FakeKeys:
    """Keys pressed by the test."""

    def __init__(self, target: Target) -> None:
        self.target = target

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


Hear = Callable[[float, int], None]
Take = Callable[[Hear, FakeKeys], None]


def spoken(loudness: float) -> Take:
    """One recording of 1.45 s."""

    def take(hear: Hear, keys: FakeKeys) -> None:
        hear(loudness, 50)
        keys.pressed(keys.target)
        hear(loudness, 100)
        keys.released(keys.target)
        hear(loudness, 50)

    return take


def install_microphone(
    monkeypatch: pytest.MonkeyPatch, keys: FakeKeys, takes: list[Take], refused_starts: set[int]
) -> FakePortAudio:
    """Install a microphone that plays one take for each opening, falls silent, and ends the tool after the last."""
    remaining = iter(takes)

    class Stream:
        def __init__(self, callback: Callable, **_: object) -> None:
            self.samplerate = float(RATE)
            self._callback = callback
            self._take = next(remaining, None)
            if self._take is None:
                raise KeyboardInterrupt

        def start(self) -> None:
            threading.Thread(target=self._play, daemon=True).start()

        def close(self) -> None:
            pass

        def _play(self) -> None:
            time.sleep(0.3)
            self._take(self._hear, keys)

        def _hear(self, loudness: float, blocks: int) -> None:
            for _ in range(blocks):
                self._callback(numpy.full((BLOCK, 1), loudness, numpy.float32), BLOCK, None, None)

    library = FakePortAudio(Stream, refused_starts)
    monkeypatch.setitem(sys.modules, "sounddevice", library)
    return library


def run(
    monkeypatch: pytest.MonkeyPatch,
    takes: list[Take],
    folder: Path,
    *,
    keep: bool = False,
    refused_starts: frozenset[int] = frozenset(),
) -> tuple[FakePortAudio, list[Request]]:
    """Run the tool with one target until the takes are over, and return the library and the requests of the target."""
    with message_server(*[201] * len(takes)) as server:
        target = Target("Gangolf", "F9", "gangolf", server.address)
        keys = FakeKeys(target)
        library = install_microphone(monkeypatch, keys, takes, set(refused_starts))
        configuration = Configuration("qwen3-asr-1.7b", "auto", [], {}, "", keep, [target])
        api_keys = ApiKeys(folder / "api-keys.json")
        api_keys.store("Gangolf", "KEYID.SECRET")
        sender = Sender(api_keys, folder / "unsent", Display())
        with pytest.raises(KeyboardInterrupt):
            Live(configuration, LoudnessTranscriber(), sender, Display(), folder / "recordings").run(keys)
    return library, server.requests


def texts(requests: list[Request]) -> list[str]:
    return [request.message["chunks"][0]["data"] for request in requests]


def test_run_when_a_key_is_pressed_once_shows_the_text_and_sends_it_once(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    _, requests = run(monkeypatch, [spoken(0.5)], tmp_path)

    assert capsys.readouterr().out.splitlines() == [
        "Microphone: Desk microphone",
        "Ready. Hold F9 for Gangolf. Ctrl+C ends.",
        "REC → Gangolf",
        "transcribing → Gangolf",
        "Gangolf: 23200 samples (en, 0.5 s)",
        "Gangolf: sent",
        "microphone lost, trying to open it again",
    ]
    assert texts(requests) == ["23200 samples"]
    assert not (tmp_path / "recordings").exists()


def test_run_when_keeping_is_on_writes_one_file_for_each_recording_and_sends_only_text(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    _, requests = run(monkeypatch, [spoken(0.5), spoken(0.0), spoken(0.99)], tmp_path, keep=True)

    lines = capsys.readouterr().out.splitlines()
    assert lines[0] == f"Recordings are being kept in {tmp_path / 'recordings'}"
    assert [line for line in lines if line.startswith("Gangolf: ")] == [
        "Gangolf: 23200 samples (en, 0.5 s)",
        "Gangolf: sent",
        "Gangolf: no speech",
        "Gangolf: FAILED, out of memory",
    ]
    assert texts(requests) == ["23200 samples"]
    assert lines.count("microphone lost, trying to open it again") == 3
    assert lines.count("Microphone: Desk microphone") == 3
    files = sorted((tmp_path / "recordings").iterdir())
    assert all(file.name.endswith("-Gangolf.wav") for file in files)
    assert [round(float(read_wav(file).max()), 2) for file in files] == [0.5, 0.0, 0.99]


def test_run_when_portaudio_does_not_restart_tries_again(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    library, requests = run(monkeypatch, [spoken(0.5), spoken(0.5)], tmp_path, refused_starts=frozenset({2}))

    assert library.starts == 4
    assert texts(requests) == ["23200 samples"] * 2
    assert capsys.readouterr().out.splitlines().count("Microphone: Desk microphone") == 2


def test_run_when_the_microphone_is_lost_while_a_key_is_held_sends_what_was_said(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    def take(hear: Hear, keys: FakeKeys) -> None:
        hear(0.5, 50)
        keys.pressed(keys.target)
        hear(0.5, 100)

    _, requests = run(monkeypatch, [take], tmp_path)

    assert texts(requests) == ["20800 samples"]


def test_run_when_a_key_was_pressed_without_a_microphone_does_not_record_later(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    order: list[str] = []

    def press_while_lost(hear: Hear, keys: FakeKeys) -> None:
        hear(0.5, 50)
        time.sleep(LOST_SECONDS * 1.5)
        keys.pressed(keys.target)
        order.append("pressed")

    def speak(hear: Hear, keys: FakeKeys) -> None:
        order.append("opened again")
        hear(0.5, 100)

    _, requests = run(monkeypatch, [press_while_lost, speak], tmp_path)

    assert order == ["pressed", "opened again"]
    assert "REC → Gangolf" not in capsys.readouterr().out
    assert requests == []


def test_run_when_only_key_repeats_arrive_notices_the_lost_microphone(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    opened_again = threading.Event()
    repeats: list[bool] = []

    def repeat(hear: Hear, keys: FakeKeys) -> None:
        hear(0.5, 50)
        for _ in range(LOST_SECONDS * 40):
            keys.pressed(keys.target)
            repeats.append(opened_again.wait(0.1))
            if repeats[-1]:
                return

    run(monkeypatch, [repeat, lambda hear, keys: opened_again.set()], tmp_path)

    assert len(repeats) > 10
    assert repeats[-1]
