"""A speech model that hums instead of speaking."""

import math
from collections.abc import Iterator

import numpy

RATE = 24_000
PIECE_SECONDS = 0.5


class FakeSpeech:
    """Yields pieces of a tone and notes what it was asked to say."""

    sample_rate = RATE

    def __init__(self, pieces: int) -> None:
        self.asked: list[tuple[str, str, str]] = []
        self._pieces = pieces

    def speak(self, text: str, voice: str, language: str) -> Iterator[numpy.ndarray]:
        """Yield the tone."""
        self.asked.append((text, voice, language))
        length = int(RATE * PIECE_SECONDS)
        tone = 0.4 * numpy.sin(numpy.arange(length, dtype=numpy.float32) * 2 * math.pi * 440 / RATE)
        for _ in range(self._pieces):
            yield tone.astype(numpy.float32)
