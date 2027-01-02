"""Counting of wrong words."""

import re

LONGEST_COMPOUND = 3
JOINT = re.compile(r"(?<=[^\W\d_])[-‐‑'’](?=\w)")
WORD = re.compile(r"\d+|[^\W\d_]+")
SPELLINGS = {
    "noch einmal": "nochmal",
    "noch ein mal": "nochmal",
    "gerne": "gern",
    "okay": "ok",
    "z b": "zb",
    "zum beispiel": "zb",
    "evt": "eventuell",
    "evtl": "eventuell",
    "bzw": "beziehungsweise",
    "usw": "und so weiter",
    "gig": "gb",
    "gigabyte": "gb",
    "eins": "1",
    "one": "1",
    "zwei": "2",
    "two": "2",
    "drei": "3",
    "three": "3",
    "vier": "4",
    "four": "4",
    "fünf": "5",
    "five": "5",
    "sechs": "6",
    "six": "6",
    "sieben": "7",
    "seven": "7",
    "acht": "8",
    "eight": "8",
    "neun": "9",
    "nine": "9",
    "zehn": "10",
    "ten": "10",
}
SPELLING = re.compile(rf"\b({'|'.join(SPELLINGS)})\b")


def to_words(text: str) -> list[str]:
    """Return the words of a text in one spelling, without case and punctuation."""
    plain = " ".join(WORD.findall(JOINT.sub("", text.casefold())))
    return SPELLING.sub(lambda match: SPELLINGS[match[0]], plain).split()


def count_errors(reference: list[str], heard: list[str]) -> int:
    """Return how many words are wrong, missing or added. Words written together or apart are equal."""
    errors = [list(range(len(heard) + 1))]
    for read in range(1, len(reference) + 1):
        errors.append([read])
        for given in range(1, len(heard) + 1):
            equal = [
                errors[read - left][given - right]
                for left in range(1, min(read, LONGEST_COMPOUND) + 1)
                for right in range(1, min(given, LONGEST_COMPOUND) + 1)
                if "".join(reference[read - left:read]) == "".join(heard[given - right:given])
            ]
            wrong = 1 + min(errors[read - 1][given], errors[read][given - 1], errors[read - 1][given - 1])
            errors[read].append(min([wrong, *equal]))
    return errors[-1][-1]
