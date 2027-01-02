"""What of a text may be read aloud."""

import re

from gangolf_audio.errors import ToolError
from gangolf_audio.sentences import sentences_of

LONGEST_TEXT = 600
LONGEST_PLAIN_RUN = 19
LOOKS_LIKE_A_KEY = "looks like a key"
NOTHING_TO_SAY = "nothing left to say"
LEFT_OUT = "\0"

KEY_PREFIX = re.compile(
    r"(?<![A-Za-z0-9])(?:sk-|ghp_|gho_|ghu_|ghs_|ghr_|github_pat_|glpat-|xox[abprs]-|AKIA|AIza|hf_)[\w-]{8,}"
)
CODE_BLOCK = re.compile(r"^[ \t]*(```|~~~).*?(?:^[ \t]*\1[ \t]*$|\Z)", re.MULTILINE | re.DOTALL)
TITLED_LINKS = (
    re.compile(r"!?\[(?P<title>[^\]]*)\]\([^)\s]*(?:\s+\"[^\"]*\")?\)"),
    re.compile(r"<(?:https?://|mailto:)[^|>\s]*\|(?P<title>[^>]*)>"),
)
UNREADABLE = tuple(
    re.compile(pattern)
    for pattern in (
        r"<?\b(?:[a-z][a-z0-9+.-]*://|www\.|mailto:)\S+",
        r"[\w.+-]+@[\w-]+(?:\.[\w-]+)+",
        r"(?<![\w.])(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?(?:/\S*)?(?!\w|\.\d)",
        r"(?<![\w:])(?:(?:[0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}"
        r"|(?:[0-9A-Fa-f]{1,4}:)+:(?:[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{1,4})*)?"
        r"|::[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{1,4})*)(?![\w:])",
        r"\b(?:[\w-]+\.)+(?:com|net|org|io|de|at|ch|eu|uk|ai|app|dev|gg|tv|me|ly|co|info)\b(?::\d+)?(?:/\S*)?",
        r"(?<![\w/<])(?:~|\.{1,2})?/[\w.~-]+(?:/[\w.~-]*)*",
        r"(?<![\w/])(?=[\w./-]*[A-Za-z])(?:[\w.-]+/){2,}[\w.-]*",
        r"(?<![\w/])[\w.-]+/[\w.-]*\w\.[A-Za-z]\w{0,5}\b",
        r"\b[A-Za-z]:\\\S*|\S*\w\\\w\S*",
    )
)
EMOTES = re.compile(
    r"(?<!\S)(?:4Head|BibleThump|CoolCat|DansGame|FrankerZ|HeyGuys|Jebaited|Kappa|KappaPride|KEKW|Kreygasm|LUL|LULW"
    r"|monkaS|NotLikeThis|OMEGALUL|Pog|PogChamp|PogU|ResidentSleeper|Sadge|SeemsGood|TriHard|TwitchUnity|VoHiYo"
    r")(?![\w'-])"
)
EMOJI = re.compile("[\u200d\u2600-\u27bf\u2b00-\u2bff\ufe0f\U0001f000-\U0001faff]|:[a-z_+][a-z0-9_+-]*:")
LINE_MARKUP = re.compile(r"^[ \t]*(?:#{1,6}[ \t]+|>[ \t]*|[-*+][ \t]+|\d+\.[ \t]+)+", re.MULTILINE)
EMPHASIS = re.compile(r"[*`]+|~~|(?<!\w)_+|_+(?!\w)")
MENTION = re.compile(r"(?<![\w.])@(?=\w)")


def clean_up(text: str) -> str:
    """Return what may be read of a text, or raise with the reason why nothing of it may be."""
    readable = text
    for link in TITLED_LINKS:
        readable = link.sub(lambda found: found["title"], readable)
    for pattern in UNREADABLE:
        readable = pattern.sub(LEFT_OUT, readable)
    if KEY_PREFIX.search(text) or any(_is_mixed_run(run) for run in readable.replace(LEFT_OUT, " ").split()):
        raise ToolError(LOOKS_LIKE_A_KEY)

    readable = CODE_BLOCK.sub("", readable)
    readable = "\n".join(line for line in readable.splitlines() if "|" not in line)
    readable = LINE_MARKUP.sub("", readable)
    for markup in (EMOTES, EMOJI, EMPHASIS, MENTION):
        readable = markup.sub("", readable)
    sentences = [" ".join(sentence.split()) for sentence in sentences_of(readable) if LEFT_OUT not in sentence]
    spoken = _shortened([sentence for sentence in sentences if any(character.isalnum() for character in sentence)])
    if not spoken:
        raise ToolError(NOTHING_TO_SAY)
    return spoken


def _is_mixed_run(run: str) -> bool:
    return len(run) > LONGEST_PLAIN_RUN and any(map(str.isalpha, run)) and any(map(str.isdigit, run))


def _shortened(sentences: list[str]) -> str:
    text = " ".join(sentences)
    if len(text) <= LONGEST_TEXT:
        return text
    kept = ""
    for sentence in sentences:
        longer = f"{kept} {sentence}".lstrip()
        if len(longer) > LONGEST_TEXT:
            break
        kept = longer
    return kept or text[:LONGEST_TEXT + 1].rsplit(" ", 1)[0]
