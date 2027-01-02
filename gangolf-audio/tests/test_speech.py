from pathlib import Path
from types import SimpleNamespace

import numpy
import pytest

from gangolf_audio import supertonic_speech
from gangolf_audio.errors import ToolError
from gangolf_audio.sentences import sentences_of
from gangolf_audio.supertonic_speech import SupertonicSpeech

UNKNOWN = "„ஔ"


class Model:
    """Stands for the loaded model: it refuses unknown characters, and each sound is as long as its sentence."""

    sample_rate = 100

    def __init__(self, asked: list[tuple], **_: object) -> None:
        self._asked = asked
        processor = SimpleNamespace(validate_text=lambda text: (True, [c for c in UNKNOWN if c in text]))
        self.model = SimpleNamespace(text_processor=processor)

    def get_voice_style(self, voice: str) -> str:
        return f"style of {voice}"

    def synthesize(self, text: str, style: str, lang: str) -> tuple[numpy.ndarray, None]:
        if set(text) & set(UNKNOWN):
            raise ValueError("unsupported character")
        self._asked.append((text, style, lang))
        return numpy.ones((1, len(text)), numpy.float32), None


def speech(monkeypatch: pytest.MonkeyPatch, asked: list[tuple]) -> SupertonicSpeech:
    monkeypatch.setattr(supertonic_speech, "TTS", lambda **options: Model(asked, **options))
    return SupertonicSpeech(Path("model"))


def test_speak_when_a_text_has_sentences_yields_one_sound_for_each_with_a_pause_between(
    monkeypatch: pytest.MonkeyPatch
) -> None:
    asked: list[tuple] = []
    pieces = speech(monkeypatch, asked).speak("One. Three?", "F3", "en")

    first = next(pieces)

    assert asked == [("One.", "style of F3", "en")]
    assert [len(first), *map(len, pieces)] == [4, 20, 6]


def test_speak_when_a_text_has_characters_the_model_does_not_know_leaves_them_out(
    monkeypatch: pytest.MonkeyPatch
) -> None:
    asked: list[tuple] = []

    list(speech(monkeypatch, asked).speak("Er sagt „Ja. ஔ. Gut.", "M3", "de"))

    assert [text for text, _, _ in asked] == ["Er sagt  Ja.", "Gut."]


def test_speak_when_the_model_knows_no_character_says_so(monkeypatch: pytest.MonkeyPatch) -> None:
    with pytest.raises(ToolError, match="knows no character of this text"):
        list(speech(monkeypatch, []).speak("ஔ.", "F3", "en"))


def test_sentences_of_when_a_text_has_line_ends_and_marks_splits_at_both() -> None:
    assert sentences_of("One 3.14! Two…\nThree\n") == ["One 3.14!", "Two…", "Three"]
