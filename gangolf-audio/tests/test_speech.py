import os
from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace

import pytest
from pokka.frontend.normalizer import normalize_text

from gangolf_audio import pokka_speech
from gangolf_audio.errors import ToolError
from gangolf_audio.pokka_speech import PokkaSpeech

SOUNDS = {"DiVoid": "dˈivɔɪd", "Retry": "", "Pull Request": ""}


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

    assert model.frontend.asked == [("en", "[divoid](/dˈivɔɪd/) has a retry.", True)]


def test_speak_when_a_german_text_has_terms_puts_english_sounds_between(monkeypatch: pytest.MonkeyPatch) -> None:
    _, model, _ = speech(monkeypatch, SOUNDS)

    ids = model.frontend.encode("de", "Der Pull Request in divoid.")

    assert ids == ["<de>", "literal Der", "Pull Request", "literal  in", "[DiVoid](/dˈivɔɪd/)", "literal ."]


def test_speak_when_the_english_sounds_of_a_term_hold_spaces_leaves_them_out_in_a_german_text(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    model_speech, model, _ = speech(monkeypatch, SOUNDS)
    space = model.frontend._literal(" ")[0]
    german = model_speech._encode
    english = ["<en>", "<en:p>", space, "<en:r>"]
    asked = []

    def encode(language: str, text: str, **options: object) -> list:
        if language == "de":
            return german(language, text, **options)
        asked.append(text)
        return english if text else english[:1]

    model_speech._encode = encode

    ids = model.frontend.encode("de", "Der Pull Request.")

    assert asked[0] == "Pull Request"
    assert ids == ["<de>", "literal Der", "<en:p>", "<en:r>", "literal ."]


def test_speak_when_a_german_text_with_a_term_has_numbers_reads_them_as_without_the_term(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    _, model, _ = speech(monkeypatch, SOUNDS)
    sentence = "92 ist 14 Zeilen lang, in DiVoid am 3.1. schon 1.250 Knoten."

    ids = model.frontend.encode("de", sentence)

    assert ids == [
        "<de>",
        "literal zweiundneunzig ist vierzehn Zeilen lang, in",
        "[DiVoid](/dˈivɔɪd/)",
        "literal  am dritten Januar schon eintausendzweihundertfünfzig Knoten.",
    ]
    assert ids[1].removeprefix("literal ") + " DiVoid" + ids[3].removeprefix("literal ") == normalize_text(sentence, "de")


@pytest.mark.parametrize("term", ["C++", ".NET", "GPT-4"])
def test_speak_when_a_term_has_signs_or_digits_finds_it_in_a_german_text(
    term: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    _, model, _ = speech(monkeypatch, {term: ""})

    ids = model.frontend.encode("de", f"Nimm {term} dafür.")

    assert ids == ["<de>", "literal Nimm", term, "literal  dafür."]


def test_speak_when_a_term_has_signs_marks_it_in_an_english_text(monkeypatch: pytest.MonkeyPatch) -> None:
    _, model, _ = speech(monkeypatch, {"C++": "sˈi"})

    model.frontend.encode("en", "Use C++ now.")

    assert model.frontend.asked == [("en", "Use [C++](/sˈi/) now.", True)]


@pytest.mark.parametrize("language", ["de", "en"])
def test_speak_when_a_term_begins_another_takes_the_longer_one(
    language: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    _, model, _ = speech(monkeypatch, {"Pull": "pˈʊl", "Pull Request": "ɹ"})

    model.frontend.encode(language, "Der Pull Request.")

    marked = [text for asked_language, text, _ in model.frontend.asked if asked_language == "en" and text]
    assert marked == [("Der " if language == "en" else "") + "[Pull Request](/ɹ/)" + ("." if language == "en" else "")]


@pytest.mark.parametrize("sounds", ["nope7", "a/b", "/dˈivɔɪd/", " "])
def test_init_when_a_sound_notation_is_not_english_ipa_refuses_it_before_loading(
    sounds: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    with pytest.raises(ToolError, match="is not the sound of DiVoid in English IPA"):
        speech(monkeypatch, {"DiVoid": sounds})


@pytest.mark.parametrize("sounds", [SOUNDS, {}])
@pytest.mark.parametrize("language", ["de", "en"])
def test_speak_when_a_text_has_no_term_with_sounds_encodes_it_as_it_is(
    language: str, sounds: dict[str, str], monkeypatch: pytest.MonkeyPatch
) -> None:
    _, model, _ = speech(monkeypatch, sounds)

    ids = model.frontend.encode(language, "Retryable [one](/two/).")

    assert ids == [f"<{language}>", "Retryable [one](/two/)."]
    assert model.frontend.asked == [(language, "Retryable [one](/two/).", False)]
