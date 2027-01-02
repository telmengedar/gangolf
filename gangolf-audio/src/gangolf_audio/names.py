"""Names that are misheard, and the guard against names nobody said."""

import re
from difflib import SequenceMatcher


def vocabularies(names: list[str]) -> list[list[str]]:
    """Return the name lists one recording can be run with: all names, then none for the guard."""
    return [names, []] if names else [[]]


def contains_name(text: str, names: list[str]) -> bool:
    """Whether a text contains one of the names."""
    return any(is_name for _, is_name in _tokens(text, names))


def adds_name(listed: str, plain: str, names: list[str]) -> bool:
    """Whether the text made with the name list has a name where the text made without it has no word."""
    listed_tokens = _tokens(listed, names)
    plain_tokens = _tokens(plain, names)
    matcher = SequenceMatcher(None, plain_tokens, listed_tokens, autojunk=False)
    return any(
        operation != "equal"
        and plain_end - plain_start < listed_end - listed_start
        and any(is_name for _, is_name in listed_tokens[listed_start:listed_end])
        for operation, plain_start, plain_end, listed_start, listed_end in matcher.get_opcodes()
    )


def misheard(spelling: str) -> re.Pattern[str]:
    """Return the pattern that finds a misheard spelling as whole words."""
    re.compile(spelling)
    return re.compile(rf"(?<!\w)(?:{spelling})(?!\w)")


def correct_names(text: str, corrections: dict[str, str]) -> str:
    """Return a text in which the right name replaces all whole words that match a misheard spelling."""
    for heard, name in corrections.items():
        text = misheard(heard).sub(lambda match: match[0] and name, text)
    return text


def _tokens(text: str, names: list[str]) -> list[tuple[str, bool]]:
    words = _words(text)
    spellings = [_words(name) for name in names]
    tokens = []
    while words:
        length = next((len(name) for name in spellings if name and _starts_with(words, name)), 0)
        tokens.append((" ".join(words[:length or 1]), length > 0))
        words = words[length or 1:]
    return tokens


def _starts_with(words: list[str], name: list[str]) -> bool:
    start = words[:len(name)]
    return start == name or start == [*name[:-1], f"{name[-1]}s"]


def _words(text: str) -> list[str]:
    return re.findall(r"\w+", text.casefold())
