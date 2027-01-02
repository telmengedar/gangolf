from pathlib import Path

import pytest

from gangolf_audio import cli
from gangolf_audio.errors import ToolError
from gangolf_audio.models import ModelStore
from gangolf_audio.speech_models import SPEECH_MODELS, SpeechModel
from pipewire import install, source
from servers import message_server


def run(monkeypatch: pytest.MonkeyPatch, home: Path, *arguments: str) -> None:
    monkeypatch.setenv("HOME", str(home))
    monkeypatch.setattr("sys.argv", ["gangolf-audio", *arguments])
    cli.main()


def sink(name: str) -> dict:
    """One output as pw-dump shows it."""
    return source(name, name, **{"media.class": "Audio/Sink"})


def refuse_to_load(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(SpeechModel, "load", lambda *_: pytest.fail("the model was loaded"))


def test_say_when_the_voice_outputs_are_missing_names_the_command(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    refuse_to_load(monkeypatch)
    install(monkeypatch, tmp_path, [])

    with pytest.raises(SystemExit, match="no output Voice Selene. Create it with: .* gangolf-audio outputs"):
        run(monkeypatch, tmp_path, "say", "Selene")


def test_say_when_a_text_may_not_be_read_says_why_and_not_the_text(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    refuse_to_load(monkeypatch)

    run(monkeypatch, tmp_path, "say", "Selene", "The key is sk-abcdefgh12345.")

    shown = capsys.readouterr().out
    assert "Selene: NOT SPOKEN (looks like a key)" in shown
    assert "abcdefgh" not in shown


def test_say_when_the_name_has_no_voice_does_not_speak(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    refuse_to_load(monkeypatch)
    folder = tmp_path / ".config" / "gangolf-audio"
    folder.mkdir(parents=True)
    (folder / "config.toml").write_text('voices = { Gangolf = { model = "supertonic-3", voice = "M1" } }\n')

    run(monkeypatch, tmp_path, "say", "Selene", "Hello.")

    assert "Selene: NOT SPOKEN (no voice is set for this name)" in capsys.readouterr().out


def test_say_when_the_name_is_no_target_lists_them(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    with pytest.raises(SystemExit, match="the settings have no target Toni, there are: Selene, Gangolf"):
        run(monkeypatch, tmp_path, "say", "Toni", "Hello.")


@pytest.mark.parametrize("listen_on", ["", "headphones"])
def test_say_when_no_text_is_given_speaks_an_english_and_a_german_sample(
    listen_on: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    asked = []

    class Silent:
        sample_rate = 24_000

        def speak(self, text: str, voice: str, language: str) -> list:
            asked.append((voice, language))
            return []

    monkeypatch.setattr(SpeechModel, "load", lambda *_: Silent())
    install(monkeypatch, tmp_path, [sink("voice-gangolf"), source("microphone", "Desk")])
    (tmp_path / "programs" / "pw-play").write_text("#!/bin/sh\nexit 0\n")
    (tmp_path / "programs" / "pw-play").chmod(0o755)
    folder = tmp_path / ".config" / "gangolf-audio"
    folder.mkdir(parents=True)
    (folder / "config.toml").write_text(f'listen_on = "{listen_on}"\n')

    run(monkeypatch, tmp_path, "say", "Gangolf")

    assert asked == [("M3", "en"), ("M3", "de")]
    unset = "no listening output is set" in capsys.readouterr().out
    assert unset == (listen_on == "")


def test_say_when_the_voice_output_takes_no_sound_says_so(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    class Silent:
        sample_rate = 24_000

        def speak(self, text: str, voice: str, language: str) -> list:
            return []

    monkeypatch.setattr(SpeechModel, "load", lambda *_: Silent())
    install(monkeypatch, tmp_path, [sink("voice-selene")])
    (tmp_path / "programs" / "pw-play").write_text("#!/bin/sh\nexit 1\n")
    (tmp_path / "programs" / "pw-play").chmod(0o755)

    with pytest.raises(SystemExit, match="the sound could not be played on Voice Selene"):
        run(monkeypatch, tmp_path, "say", "Selene", "Hello.")


def test_load_when_a_file_has_the_wrong_hash_refuses_it(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    with message_server(b"HTTP/1.0 200 OK\r\n\r\nother content") as server:
        store = ModelStore(tmp_path, server.address, lambda *_: None)

        with pytest.raises(ToolError, match="download of onnx/tts.json is damaged"):
            SPEECH_MODELS["supertonic-3"].load(store)

    assert [path for path in tmp_path.rglob("*") if path.is_file()] == []
