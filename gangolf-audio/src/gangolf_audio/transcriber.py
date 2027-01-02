"""From audio to text."""

import time
from dataclasses import dataclass

import numpy
from transcribe_cpp import Session, VadSession

from gangolf_audio.config import forced_language
from gangolf_audio.engine import PreparedSession
from gangolf_audio.names import adds_name, contains_name, correct_names

EXPECTED_LANGUAGES = ("de", "en")
SHORTEST_SPEECH_MS = 100


@dataclass(frozen=True)
class Transcription:
    """The text of one recording."""

    text: str
    language: str
    seconds: float


class Transcriber:
    """Speech check, model, name guard and name corrections for 16 kHz mono audio."""

    def __init__(
        self,
        speech_check: VadSession,
        session: Session | PreparedSession,
        names: list[str],
        corrections: dict[str, str],
        language: str,
    ) -> None:
        self._speech_check = speech_check
        self._session = session
        self._names = names
        self._corrections = corrections
        self._language = forced_language(language)

    def transcribe(self, samples: numpy.ndarray) -> Transcription | None:
        """Return the spoken text, or None if there is no speech."""
        started = time.monotonic()
        if not self._speech_check.run(samples, min_speech_ms=SHORTEST_SPEECH_MS).segments:
            return None

        text, language = self._recognise(samples, self._names)
        if contains_name(text, self._names):
            plain_text, plain_language = self._recognise(samples, [])
            if adds_name(text, plain_text, self._names):
                text, language = plain_text, plain_language

        if not text.strip():
            return None
        return Transcription(correct_names(text.strip(), self._corrections), language, time.monotonic() - started)

    def _recognise(self, samples: numpy.ndarray, names: list[str]) -> tuple[str, str]:
        if self._language:
            return self._session.run(samples, language=self._language, vocabulary=names).text, self._language
        result = self._session.run(samples, vocabulary=names)
        if result.language and result.language not in EXPECTED_LANGUAGES:
            return self._session.run(samples, language="en", vocabulary=names).text, "en"
        return result.text, result.language
