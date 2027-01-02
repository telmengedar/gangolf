"""Speech from the Pokka model, computed on two CPUs."""

import os
import re
from collections.abc import Iterable, Iterator
from pathlib import Path

import numpy
from pokka import PokkaTTS
from pokka.frontend.frontend import _canonicalize_en_ipa
from pokka.frontend.normalizer import normalize_text

from gangolf_audio.errors import ToolError

CPUS = 2
VARIETIES = {"en-au": "en-AU", "en-gb": "en-GB", "en-us": "en-US"}


class PokkaSpeech:
    """A loaded Pokka model that says the listed terms as English words."""

    sample_rate = PokkaTTS.SAMPLE_RATE

    def __init__(self, folder: Path, pronunciations: dict[str, str]) -> None:
        for term, sounds in pronunciations.items():
            # pokka-tts 1.2.0 drops a notation with an unknown sound without a word and offers no public check.
            if sounds and ("/" in sounds or not _canonicalize_en_ipa(sounds)):
                raise ToolError(f"pronunciations: {sounds} is not the sound of {term} in English IPA")
        os.sched_setaffinity(0, sorted(os.sched_getaffinity(0))[:CPUS])
        self._model = PokkaTTS.from_pretrained(folder, variant="pokka", backend="cpu")
        self._written = tuple(pronunciations)
        self._sounds = {term.casefold(): sounds for term, sounds in pronunciations.items()}
        self._terms = _pattern(pronunciations)
        self._encode = self._model.frontend.encode
        self._model.frontend.encode = self._encode_with_sounds

    def speak(self, text: str, voice: str, language: str) -> Iterator[numpy.ndarray]:
        """Yield the sound of a text in pieces, as the model makes them."""
        variety = VARIETIES.get(voice[:5]) if language == "en" else None
        yield from self._model.stream(text, lang=language, voice=voice, variety=variety)

    def _encode_with_sounds(self, language: str, text: str, **options: object) -> list[int]:
        if language == "en":
            marked = self._terms.sub(self._marked, text)
            if marked == text:
                return self._encode(language, text, **options)
            return self._encode(language, marked, allow_overrides=True, **options)
        written = {normalize_text(term, language).casefold(): term for term in self._written}
        parts = _pattern(written).split(normalize_text(text, language))
        if len(parts) == 1:
            return self._encode(language, text, **options)
        ids = self._encode(language, "")
        for number, part in enumerate(parts):
            if number % 2:
                ids += self._english(written[part.casefold()])
            else:
                # The model of pokka-tts 1.2.0 stops speaking at a space token in front of or between English sounds
                # in a sentence of another language, and it has no public way to put them into one.
                ids += self._model.frontend._literal(part.rstrip())
        return ids

    def _english(self, term: str) -> list[int]:
        marked = self._terms.sub(self._marked, term)
        sounds = self._encode("en", marked, allow_overrides=True)[len(self._encode("en", "")):]
        space = self._model.frontend._literal(" ")
        return [token for token in sounds if token not in space]

    def _marked(self, found: re.Match) -> str:
        sounds = self._sounds[found[0].casefold()]
        return f"[{found[0]}](/{sounds}/)" if sounds else found[0]


def _pattern(terms: Iterable[str]) -> re.Pattern:
    longest_first = "|".join(map(re.escape, sorted(terms, key=len, reverse=True)))
    return re.compile(rf"(?i)(?<!\w)({longest_first})(?!\w)" if longest_first else r"(?!)")
