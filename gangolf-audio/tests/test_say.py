from pathlib import Path

import pytest

from gangolf_audio import cli
from gangolf_audio.errors import ToolError
from gangolf_audio.models import ModelFile, ModelStore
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


def write_settings(home: Path, settings: str) -> None:
    folder = home / ".config" / "gangolf-audio"
    folder.mkdir(parents=True)
    (folder / "config.toml").write_text(settings)


def player(monkeypatch: pytest.MonkeyPatch, folder: Path, status: int) -> None:
    """Put a pw-dump with one output and a pw-play that ends with the status on the path."""
    install(monkeypatch, folder, [sink("desktop"), source("microphone", "Desk")])
    (folder / "programs" / "pw-play").write_text(f"#!/bin/sh\nexit {status}\n")
    (folder / "programs" / "pw-play").chmod(0o755)


@pytest.mark.parametrize(
    ("settings", "message"),
    [
        ("", "no output is chosen for the voices. Choose one with: .* gangolf-audio outputs"),
        ('play_on = "headphones"\n', "the output headphones is not there"),
    ],
)
def test_say_when_the_output_is_unset_or_missing_names_the_command(
    settings: str, message: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    refuse_to_load(monkeypatch)
    player(monkeypatch, tmp_path, 0)
    write_settings(tmp_path, settings)

    with pytest.raises(SystemExit, match=message):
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
    (folder / "config.toml").write_text('voices = { Gangolf = { en = { model = "pokka", voice = "en-us-m" } } }\n')

    run(monkeypatch, tmp_path, "say", "Selene", "Hello.")

    assert "Selene: NOT SPOKEN (no voice is set for this name in en)" in capsys.readouterr().out


def test_say_when_the_name_is_no_target_lists_them(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    with pytest.raises(SystemExit, match="the settings have no target Toni, there are: Selene, Gangolf"):
        run(monkeypatch, tmp_path, "say", "Toni", "Hello.")


def test_say_when_no_text_is_given_speaks_an_english_and_a_german_sample(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    asked = []

    class Silent:
        sample_rate = 24_000

        def speak(self, text: str, voice: str, language: str) -> list:
            asked.append((voice, language))
            return []

    monkeypatch.setattr(SpeechModel, "load", lambda *_: Silent())
    player(monkeypatch, tmp_path, 0)
    write_settings(tmp_path, 'play_on = "desktop"\n')

    run(monkeypatch, tmp_path, "say", "Gangolf")

    assert asked == [("en-us-m2", "en"), ("de", "de")]


def test_say_when_the_output_takes_no_sound_says_so(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    class Silent:
        sample_rate = 24_000

        def speak(self, text: str, voice: str, language: str) -> list:
            return []

    monkeypatch.setattr(SpeechModel, "load", lambda *_: Silent())
    player(monkeypatch, tmp_path, 1)
    write_settings(tmp_path, 'play_on = "desktop"\n')

    with pytest.raises(SystemExit, match="the sound could not be played on desktop"):
        run(monkeypatch, tmp_path, "say", "Selene", "Hello.")


def test_load_when_a_file_has_the_wrong_hash_refuses_it(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    with message_server(b"HTTP/1.0 200 OK\r\n\r\nother content") as server:
        store = ModelStore(tmp_path, server.address, lambda *_: None)

        with pytest.raises(ToolError, match="download of pokka-q8/config.json is damaged"):
            SPEECH_MODELS["pokka"].load(store, ["de"], {})

    assert [path for path in tmp_path.rglob("*") if path.is_file()] == []


def test_say_when_the_languages_have_different_models_loads_each_with_the_voices_it_needs(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    opened = []

    class Silent:
        sample_rate = 24_000

        def __init__(self, folder: Path, pronunciations: dict[str, str]) -> None:
            opened.append(folder)

        def speak(self, text: str, voice: str, language: str) -> list:
            return []

    models = tmp_path / ".local" / "share" / "gangolf-audio" / "models"
    for name, voice in (("first", "V"), ("second", "X")):
        file = ModelFile("maker/model", "revision", "model.bin", 0, "unused, the file is there")
        needed = ModelFile("maker/model", "revision", "needed.bin", 0, "unused, the file is there")
        unused = ModelFile("maker/model", "revision", "unused.bin", 0, "never fetched")
        monkeypatch.setitem(SPEECH_MODELS, name, SpeechModel((file,), {voice: needed, "W": unused}, Silent))
        (models / name).mkdir(parents=True)
        (models / name / "model.bin").touch()
        (models / name / "needed.bin").touch()
    voices = 'voices = { Selene = { en = { model = "first", voice = "V" }, de = { model = "second", voice = "X" } } }'
    write_settings(tmp_path, f'play_on = "desktop"\n{voices}\n')
    player(monkeypatch, tmp_path, 0)

    run(monkeypatch, tmp_path, "say", "Selene")

    assert sorted(opened) == [models / "first", models / "second"]
