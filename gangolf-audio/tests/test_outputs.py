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
from gangolf_audio.errors import ToolError
from gangolf_audio.microphone import Microphone
from gangolf_audio.player import play
from gangolf_audio.outputs import list_outputs
from gangolf_audio.speech_models import SpeechModel
from pipewire import install, source
from real_pipewire import RATE, RealPipeWire, loud_samples, wait_for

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
    monkeypatch.setattr(SpeechModel, "load", lambda *_: speech)
    return speech


def set_up(monkeypatch: pytest.MonkeyPatch, pipewire: RealPipeWire) -> None:
    """Add a second output, and choose the virtual channel of the two for the voices."""
    pipewire.add_device("desktop")
    run(monkeypatch, "outputs", typed="1\n")


def stored(pipewire: RealPipeWire) -> str:
    return load_configuration(pipewire.home / ".config" / "gangolf-audio" / "config.toml").play_on


def record(pipewire: RealPipeWire, folder: Path, outputs: list[str], play: object) -> dict[str, int]:
    """Record outputs while something plays, and return the loud samples of each."""
    recorders = [pipewire.record(output, folder / f"{output}.raw") for output in outputs]
    play()
    time.sleep(1)
    for recorder in recorders:
        recorder.terminate()
        recorder.wait()
    return {output: loud_samples(folder / f"{output}.raw") for output in outputs}


def test_outputs_when_a_number_is_typed_stores_that_output_and_creates_none(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    set_up(monkeypatch, pipewire)

    shown = capsys.readouterr().out
    assert "1  Desktop (effect or virtual, no device)" in shown
    assert "2  Headphones (effect or virtual, no device)" in shown
    assert stored(pipewire) == "desktop"
    assert pipewire.outputs() == ["desktop", "headphones"]
    assert not (pipewire.home / ".config" / "pipewire" / "pipewire.conf.d" / "50-gangolf-audio.conf").exists()


@pytest.mark.parametrize(
    ("typed", "status"), [("\n", None), ("7\n", "gangolf-audio: 7 is not a number of this list, nothing was changed")]
)
def test_outputs_when_no_output_is_chosen_stores_none(
    typed: str, status: str | None, pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch
) -> None:
    ended = None

    try:
        run(monkeypatch, "outputs", typed=typed)
    except SystemExit as error:
        ended = error.code

    assert ended == status
    assert stored(pipewire) == ""


def test_say_when_an_output_is_chosen_plays_on_it_alone(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    speech = hum(monkeypatch)
    set_up(monkeypatch, pipewire)

    loud = record(pipewire, tmp_path, ["desktop", "headphones"], lambda: run(monkeypatch, "say", "Selene", "Hello."))

    assert loud["desktop"] > 1.5 * RATE
    assert loud["headphones"] == 0
    assert speech.asked == [("Hello.", "en-gb-f", "en")]
    assert "Selene: speaking, first sound after" in capsys.readouterr().out


@pytest.mark.parametrize(("chosen", "message"), [(False, "no output is chosen"), (True, "desktop is not there")])
def test_say_when_the_output_is_unset_or_gone_plays_nowhere(
    chosen: bool, message: str, pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    speech = hum(monkeypatch)
    if chosen:
        set_up(monkeypatch, pipewire)
        pipewire.remove("desktop")

    def speak() -> None:
        with pytest.raises(SystemExit, match=message):
            run(monkeypatch, "say", "Gangolf", "Hello.")

    loud = record(pipewire, tmp_path, ["headphones"], speak)

    assert speech.asked == []
    assert loud["headphones"] == 0


def test_play_when_the_output_does_not_exist_plays_on_no_other(pipewire: RealPipeWire, tmp_path: Path) -> None:
    speech = FakeSpeech(4)
    taken = []

    loud = record(
        pipewire,
        tmp_path,
        ["headphones"],
        lambda: taken.append(play("nowhere", speech.sample_rate, speech.speak("", "", ""), lambda: None)),
    )

    assert taken == [False]
    assert loud["headphones"] == 0


def test_say_when_the_output_goes_away_while_it_speaks_moves_to_no_other(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    hum(monkeypatch, pieces=8)
    set_up(monkeypatch, pipewire)
    removed = []

    def unplug() -> None:
        time.sleep(1)
        pipewire.remove("desktop")
        removed.append(True)

    def speak() -> None:
        thread = threading.Thread(target=unplug)
        thread.start()
        with pytest.raises(SystemExit, match="the sound could not be played on desktop"):
            run(monkeypatch, "say", "Selene", "Hello.")
        thread.join()

    loud = record(pipewire, tmp_path, ["headphones"], speak)

    assert removed
    assert loud["headphones"] == 0


def test_microphone_when_chosen_by_name_hears_nothing_of_a_played_voice(
    pipewire: RealPipeWire, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    hum(monkeypatch)
    set_up(monkeypatch, pipewire)
    pipewire.add_microphone("desk")
    heard: list[numpy.ndarray] = []
    microphone = Microphone("desk", heard.append)

    loud = record(pipewire, tmp_path, ["desktop"], lambda: run(monkeypatch, "say", "Selene", "Hello."))
    microphone.close()

    samples = numpy.concatenate(heard)
    assert loud["desktop"] > 1.5 * RATE
    assert len(samples) > 2 * RATE
    assert numpy.abs(samples).max() < 0.01


def test_microphone_when_the_system_would_record_an_output_refuses(pipewire: RealPipeWire) -> None:
    with pytest.raises(ToolError, match="is the output headphones, recording it would hear the voices"):
        Microphone("", lambda block: None)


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

    loud = record(pipewire, tmp_path, ["desktop"], lambda: run(monkeypatch, "say", "Selene", "Hello."))

    assert speech.asked
    assert 0.3 * RATE < loud["desktop"] < 4 * RATE


def test_list_outputs_when_an_output_is_virtual_lists_it_after_the_devices(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    virtual = source("mix", "Desktop Audio", **{"media.class": "Audio/Sink/Virtual"})
    device = source("speakers", "Speakers", **{"media.class": "Audio/Sink", "device.id": 51})
    install(monkeypatch, tmp_path, [virtual, device])

    assert [output.label for output in list_outputs()] == ["Speakers", "Desktop Audio (effect or virtual, no device)"]
