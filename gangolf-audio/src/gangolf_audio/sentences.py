"""Splitting a text into sentences."""

import re

SENTENCE_END = re.compile(r"(?<=[.!?…])\s+|\n")


def sentences_of(text: str) -> list[str]:
    """Return the sentences of a text."""
    return [sentence for sentence in SENTENCE_END.split(text) if sentence]
