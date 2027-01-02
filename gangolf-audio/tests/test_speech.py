import os
from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace

import pytest

from gangolf_audio import pokka_speech
from gangolf_audio.pokka_speech import PokkaSpeech

SOUNDS = {"DiVoid": "dɪvˈɔɪd", "Retry": "", "Pull Request": ""}


class Frontend:
    """Notes what it is asked to encode, and gives one number for each call and one for its language."""

    def __init__(self) -> None:
        self.asked: list[tuple] = []

    def encode(self, language: str, text: str, **options: object) -> list:
        self.asked.append((language, text, options.get("allow_overrides", False)))
        return [f"<{language}>", *([text] if text else [])]

    def _literal(self, text: str) -> list:
        return [f"literal {text}"]


def speech(monkeypatch: pytest.MonkeyPatch, sounds: dict[str, str]) -> tuple[PokkaSpeech, SimpleNamespace, dict]:
    seen: dict = {}
    model = SimpleNamespace(frontend=Frontend(), stream=lambda text, **options: iter([(text, options)]))

    def load(folder: Path, **options: object) -> SimpleNamespace:
        seen.update(options, folder=folder)
        return model

    monkeypatch.setattr(pokka_speech.PokkaTTS, "from_pretrained", load)
    monkeypatch.setattr(os, "sched_getaffinity", lambda _: {7, 3, 5, 1})
    monkeypatch.setattr(os, "sched_setaffinity", lambda _, cpus: seen.update(cpus=cpus))
    return PokkaSpeech(Path("model"), sounds), model, seen


def test_init_when_called_takes_two_cpus_and_loads_on_the_cpu(monkeypatch: pytest.MonkeyPatch) -> None:
    _, _, seen = speech(monkeypatch, SOUNDS)

    assert seen == {"cpus": [1, 3], "variant": "pokka", "backend": "cpu", "folder": Path("model")}


@pytest.mark.parametrize(
    ("voice", "language", "variety"),
    [("en-gb-f", "en", "en-GB"), ("en-us-m2", "en", "en-US"), ("de", "de", None), ("en-gb-f", "de", None)],
)
def test_speak_when_a_voice_is_given_streams_the_text_in_its_language_and_variety(
    voice: str, language: str, variety: str | None, monkeypatch: pytest.MonkeyPatch
) -> None:
    model_speech, _, _ = speech(monkeypatch, SOUNDS)

    pieces = list(model_speech.speak("Hello.", voice, language))

    assert pieces == [("Hello.", {"lang": language, "voice": voice, "variety": variety})]


def test_speak_when_an_english_text_has_a_term_with_sounds_marks_it(monkeypatch: pytest.MonkeyPatch) -> None:
    _, model, _ = speech(monkeypatch, SOUNDS)

    model.frontend.encode("en", "divoid has a retry.")

    assert model.frontend.asked == [("en", "[divoid](/dɪvˈɔɪd/) has a retry.", True)]


def test_speak_when_a_german_text_has_terms_puts_english_sounds_between(monkeypatch: pytest.MonkeyPatch) -> None:
    _, model, _ = speech(monkeypatch, SOUNDS)

    ids = model.frontend.encode("de", "Der Pull Request in DiVoid.")

    assert ids == [
        "<de>", "literal Der ", "Pull Request", "literal  in ", "[DiVoid](/dɪvˈɔɪd/)", "literal ."
    ]


@pytest.mark.parametrize("sounds", [SOUNDS, {}])
@pytest.mark.parametrize("language", ["de", "en"])
def test_speak_when_a_text_has_no_term_with_sounds_encodes_it_as_it_is(
    language: str, sounds: dict[str, str], monkeypatch: pytest.MonkeyPatch
) -> None:
    _, model, _ = speech(monkeypatch, sounds)

    ids = model.frontend.encode(language, "Retryable [one](/two/).")

    assert ids == [f"<{language}>", "Retryable [one](/two/)."]
    assert model.frontend.asked == [(language, "Retryable [one](/two/).", False)]
