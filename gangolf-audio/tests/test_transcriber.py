from types import SimpleNamespace

import numpy
import pytest

from gangolf_audio.transcriber import Transcriber

NAMES = ["Gangolf"]


class FakeSession:
    """A session that answers by language and name list, and records the calls."""

    def __init__(self, answers: dict[tuple[str | None, bool], tuple[str, str]]) -> None:
        self._answers = answers
        self.calls: list[tuple[str | None, bool]] = []

    def run(self, samples: numpy.ndarray, *, language: str | None = None, vocabulary: list[str]) -> SimpleNamespace:
        call = (language, bool(vocabulary))
        self.calls.append(call)
        text, reported = self._answers[call]
        return SimpleNamespace(text=text, language=reported)


class FakeSpeechCheck:
    """A speech check that hears one piece of speech of a fixed length."""

    def __init__(self, speech_ms: int) -> None:
        self._speech_ms = speech_ms

    def run(self, samples: numpy.ndarray, *, min_speech_ms: int) -> SimpleNamespace:
        return SimpleNamespace(segments=("speech",) if self._speech_ms >= min_speech_ms else ())


def transcriber(session: FakeSession, language: str = "auto", speech_ms: int = 1_000) -> Transcriber:
    return Transcriber(FakeSpeechCheck(speech_ms), session, NAMES, {}, language)


def samples() -> numpy.ndarray:
    return numpy.zeros(16_000, numpy.float32)


def test_transcribe_when_there_is_no_speech_does_not_call_the_model() -> None:
    session = FakeSession({})

    assert transcriber(session, speech_ms=0).transcribe(samples()) is None
    assert session.calls == []


def test_transcribe_when_a_word_lasts_only_a_tenth_of_a_second_returns_it() -> None:
    session = FakeSession({(None, True): ("No", "en")})

    assert transcriber(session, speech_ms=100).transcribe(samples()).text == "No"


def test_transcribe_when_text_has_no_name_runs_the_model_once() -> None:
    session = FakeSession({(None, True): (" Hello. ", "en")})

    result = transcriber(session).transcribe(samples())

    assert (result.text, result.language) == ("Hello.", "en")
    assert session.calls == [(None, True)]


def test_transcribe_when_name_is_added_returns_the_text_without_it() -> None:
    session = FakeSession({(None, True): ("Start it, Gangolf", "en"), (None, False): ("Start it", "en")})

    assert transcriber(session).transcribe(samples()).text == "Start it"
    assert session.calls == [(None, True), (None, False)]


def test_transcribe_when_name_replaces_words_keeps_the_name() -> None:
    session = FakeSession({(None, True): ("Hey Gangolf", "en"), (None, False): ("Hey gang off", "en")})

    assert transcriber(session).transcribe(samples()).text == "Hey Gangolf"
    assert session.calls == [(None, True), (None, False)]


def test_transcribe_when_only_a_listed_name_was_heard_returns_nothing() -> None:
    session = FakeSession({(None, True): ("Gangolf", "en"), (None, False): (" ", "en")})

    assert transcriber(session).transcribe(samples()) is None
    assert len(session.calls) == 2


def test_transcribe_when_another_language_is_reported_runs_again_as_english() -> None:
    session = FakeSession({(None, True): ("Helo", "cy"), ("en", True): ("Hello", "")})

    result = transcriber(session).transcribe(samples())

    assert (result.text, result.language) == ("Hello", "en")
    assert session.calls == [(None, True), ("en", True)]


@pytest.mark.parametrize("reported", ["de", "en", ""])
def test_transcribe_when_reported_language_is_expected_or_missing_does_not_run_again(reported: str) -> None:
    session = FakeSession({(None, True): ("Hallo", reported)})

    assert transcriber(session).transcribe(samples()).language == reported
    assert session.calls == [(None, True)]


def test_transcribe_when_language_is_fixed_uses_it() -> None:
    session = FakeSession({("de", True): ("Hallo", "")})

    assert transcriber(session, language="de").transcribe(samples()).language == "de"
    assert session.calls == [("de", True)]
