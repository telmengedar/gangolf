"""Speech from the Pokka model, computed on two CPUs."""

import os
import re
from collections.abc import Iterator
from pathlib import Path

import numpy
from pokka import PokkaTTS

CPUS = 2
VARIETIES = {"en-au": "en-AU", "en-gb": "en-GB", "en-us": "en-US"}


class PokkaSpeech:
    """A loaded Pokka model that says the listed terms as English words."""

    sample_rate = PokkaTTS.SAMPLE_RATE

    def __init__(self, folder: Path, pronunciations: dict[str, str]) -> None:
        os.sched_setaffinity(0, sorted(os.sched_getaffinity(0))[:CPUS])
        self._model = PokkaTTS.from_pretrained(folder, variant="pokka", backend="cpu")
        self._sounds = {term.casefold(): sounds for term, sounds in pronunciations.items()}
        terms = "|".join(map(re.escape, sorted(pronunciations, key=len, reverse=True)))
        self._terms = re.compile(rf"(?i)\b({terms})\b" if terms else r"(?!)")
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
        parts = self._terms.split(text)
        if len(parts) == 1:
            return self._encode(language, text, **options)
        ids = self._encode(language, "")
        for number, part in enumerate(parts):
            if number % 2:
                marked = self._terms.sub(self._marked, part)
                ids += self._encode("en", marked, allow_overrides=True)[len(self._encode("en", "")):]
            elif part:
                # pokka-tts 1.2.0 has no public way to put English sounds into a sentence of another language.
                ids += self._model.frontend._literal(part)
        return ids

    def _marked(self, found: re.Match) -> str:
        sounds = self._sounds[found[0].casefold()]
        return f"[{found[0]}](/{sounds}/)" if sounds else found[0]
