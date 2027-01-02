import io
import threading
import time
from collections.abc import Iterator
from pathlib import Path

import numpy
import pytest

from fake_speech import FakeSpeech
from gangolf_audio import cli
from gangolf_audio.config import load_configuration
from gangolf_audio.speech_models import SPEECH_MODELS, SpeechModel
from pipewire import install
from real_pipewire import RATE, RealPipeWire, loud_samples, wait_for

VOICES = ["voice-gangolf", "voice-selene"]


@pytest.fixture
def pipewire(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Iterator[RealPipeWire]:
    pipewire = RealPipeWire(tmp_path, monkeypatch)
    try:
        pipewire.start()
        pipewire.add_device("headphones")
        wait_for(lambda: pipewire.default_output() == "headphones")
        yield pipewire
    finally:
        pipewire.stop()


def run(monkeypatch: pytest.MonkeyPatch, *arguments: str, typed: str = "") -> None:
    monkeypatch.setattr("sys.argv", ["gangolf-audio", *arguments])
    monkeypatch.setattr("sys.stdin", io.StringIO(typed))
    cli.main()


def hum(monkeypatch: pytest.MonkeyPatch, pieces: int = 4) -> FakeSpeech:
    speech = FakeSpeech(pieces)
    model = SpeechModel((), ("F3", "M3"), lambda _: speech)
    monkeypatch.setitem(SPEECH_MODELS, "supertonic-3", model)
    monkeypatch.setattr(SpeechModel, "load", lambda self, store: self.open(Path()))
    return speech


def set_up(monkeypatch: pytest.MonkeyPatch, pipewire: RealPipeWire) -> None:
    run(monkeypatch, "outputs", typed="1\n")
    wait_for(lambda: set(VOICES) <= set(pipewire.outputs()))


def record(pipewire: RealPipeWire, folder: Path, outputs: list[str], play: object) -> dict[str, int]:
    """Record outputs while something plays, and return the loud samples of each."""
    recorders = [pipewire.record(output, folder / f"{output}.raw") for output in outputs]
    play()
    time.sleep(1)
    for recorder in recorders:
        recorder.terminate()
        recorder.wait()
    return {output: loud_samples(folder / f"{output}.raw") for output in outputs}


def test_outputs_when_run_keeps_the_voices_apart(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    speech = hum(monkeypatch)
    set_up(monkeypatch, pipewire)

    loud = record(pipewire, tmp_path, [*VOICES, "headphones"], lambda: run(monkeypatch, "say", "Selene", "Hello."))

    assert loud["voice-selene"] > 1.5 * RATE
    assert loud["headphones"] > 1.5 * RATE
    assert loud["voice-gangolf"] == 0
    assert speech.asked == [("Hello.", "F3", "en")]
    shown = capsys.readouterr().out
    assert "Speech model supertonic-3 ready after" in shown
    assert "Selene: speaking, first sound after" in shown


def test_outputs_when_a_device_exists_keeps_the_system_default(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    set_up(monkeypatch, pipewire)
    time.sleep(1)

    assert pipewire.default_output() == "headphones"
    assert load_configuration(pipewire.home / ".config" / "gangolf-audio" / "config.toml").listen_on == "headphones"
    shown = capsys.readouterr().out
    assert "1  Headphones" in shown
    assert "Voice Selene (effect" not in shown


def test_outputs_when_run_twice_adds_no_second_output(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch
) -> None:
    set_up(monkeypatch, pipewire)
    first = pipewire.outputs()

    run(monkeypatch, "outputs", typed="\n")
    time.sleep(1)

    assert first == ["headphones", *VOICES]
    assert pipewire.outputs() == first


def test_outputs_when_the_system_starts_again_has_the_voice_outputs_from_the_file(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch
) -> None:
    set_up(monkeypatch, pipewire)
    pipewire.stop()

    pipewire.start()

    wait_for(lambda: pipewire.outputs() == VOICES)


@pytest.mark.parametrize(
    ("typed", "status", "stored"),
    [("\n", None, ""), ("7\n", "gangolf-audio: 7 is not a number of this list, nothing was changed", "")],
)
def test_outputs_when_no_output_is_chosen_stores_none(
    typed: str, status: str | None, stored: str, pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch
) -> None:
    ended = None

    try:
        run(monkeypatch, "outputs", typed=typed)
    except SystemExit as error:
        ended = error.code

    assert ended == status
    assert load_configuration(pipewire.home / ".config" / "gangolf-audio" / "config.toml").listen_on == stored


def test_say_when_the_listening_output_is_missing_plays_on_the_voice_output_only(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    hum(monkeypatch)
    set_up(monkeypatch, pipewire)
    pipewire.remove("headphones")
    pipewire.add_device("speakers")

    loud = record(pipewire, tmp_path, [*VOICES, "speakers"], lambda: run(monkeypatch, "say", "Gangolf", "Hello."))

    assert loud["voice-gangolf"] > 1.5 * RATE
    assert (loud["voice-selene"], loud["speakers"]) == (0, 0)
    assert "You do not hear it: headphones is not there." in capsys.readouterr().out


def test_say_when_the_listening_output_goes_away_while_it_speaks_finishes_on_the_voice_output(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    hum(monkeypatch, pieces=8)
    set_up(monkeypatch, pipewire)
    pipewire.add_device("speakers")
    removed = []

    def unplug() -> None:
        time.sleep(1)
        pipewire.remove("headphones")
        removed.append(time.monotonic())

    def speak() -> None:
        thread = threading.Thread(target=unplug)
        thread.start()
        run(monkeypatch, "say", "Selene", "Hello.")
        thread.join()

    loud = record(pipewire, tmp_path, ["voice-selene", "speakers"], speak)

    assert removed
    assert loud["voice-selene"] > 3.5 * RATE
    assert loud["speakers"] == 0
    assert "You do not hear it: headphones" in capsys.readouterr().out


def test_outputs_when_an_output_cannot_be_created_names_it(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    install(monkeypatch, tmp_path, [])
    program = tmp_path / "programs" / "pw-cli"
    program.write_text("#!/bin/sh\nexit 1\n")
    program.chmod(0o755)

    with pytest.raises(SystemExit, match="Voice Selene could not be created"):
        monkeypatch.setenv("HOME", str(tmp_path))
        run(monkeypatch, "outputs")


class Interrupted(FakeSpeech):
    """Hands over a long tone, lets it start, and is then ended by Ctrl+C."""

    def speak(self, text: str, voice: str, language: str) -> Iterator[numpy.ndarray]:
        yield from super().speak(text, voice, language)
        time.sleep(1.5)
        raise KeyboardInterrupt


def test_say_when_interrupted_ends_the_voice_at_once(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    speech = Interrupted(pieces=20)
    monkeypatch.setattr(SpeechModel, "load", lambda *_: speech)
    set_up(monkeypatch, pipewire)

    loud = record(pipewire, tmp_path, ["voice-selene"], lambda: run(monkeypatch, "say", "Selene", "Hello."))

    assert speech.asked
    assert 0.3 * RATE < loud["voice-selene"] < 4 * RATE
