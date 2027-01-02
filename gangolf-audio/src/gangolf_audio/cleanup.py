"""What of a text may be read aloud."""

import re

from gangolf_audio.errors import ToolError

LONGEST_TEXT = 600
LONGEST_PLAIN_RUN = 19
LOOKS_LIKE_A_KEY = "looks like a key"
NOTHING_TO_SAY = "nothing left to say"
LEFT_OUT = "\0"

KEY_PREFIX = re.compile(
    r"(?<![A-Za-z0-9])(?:sk-|ghp_|gho_|ghu_|ghs_|ghr_|github_pat_|glpat-|xox[abprs]-|AKIA|AIza|hf_)[\w-]{8,}"
)
CODE_BLOCK = re.compile(
    r"(`{3,}|~{3,})(?:[ \t]*[\w+#.-]*[ \t]*\n.*?(?:^[ \t>]*\1|\1(?=[ \t]*$)|\Z)|.*?(?:\1|\Z))", re.MULTILINE | re.DOTALL
)
TITLED_LINKS = (
    re.compile(r"!?\[(?P<title>[^\]]*)\]\([^)\s]*(?:\s+\"[^\"]*\")?\)"),
    re.compile(r"<(?:https?://|mailto:)[^|>\s]*\|(?P<title>[^>]*)>"),
)
UNREADABLE = tuple(
    re.compile(pattern)
    for pattern in (
        r"<?(?i:[a-z][a-z0-9+.-]*://|www\.|mailto:)\S+",
        r"[\w.+-]+@[\w-]+(?:\.[\w-]+)+",
        r"(?<!\d)(?<!\d\.)(?:\d{1,3}\.){3}\d{1,3}(?!\d|\.\d)(?::\d+)?(?:/\S*)?",
        r"(?<![0-9A-Za-z:])(?:(?:[0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}"
        r"|(?:[0-9A-Fa-f]{1,4}:)+:(?:[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{1,4})*)?"
        r"|::[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{1,4})*)(?![0-9A-Za-z:])",
        r"(?=[\w-]*[^\W\d_])[\w-]+:\d{2,5}(?:/\S*)?",
        r"(?i:localhost)(?:/\S*)?",
        r"(?<![\w/<])(?:~|\.{1,2})?/[\w.~-]+(?:/[\w.~-]*)*",
        r"(?<![\w/])(?=[\w./-]*[A-Za-z])(?:[\w.-]+/){2,}[\w.-]*",
        r"(?<![\w/])[\w.-]+/[\w.-]*\w\.[A-Za-z]\w{0,5}\b",
        r"\b[A-Za-z]:\\\S*|\S*\w\\\w\S*",
    )
)
HOST_NAME = re.compile(
    r"(?P<host>(?:[\w-]+\.)+(?:(?i:xn--)[\w-]+|[^\W\d_]{2,}))(?P<rest>(?::\d+(?:/\S*)?|/\S*)?)"
)
PRODUCT_NAMES = ("node.js", "asp.net")
EMOTES = re.compile(
    r"(?<!\S)(?:4Head|BibleThump|CoolCat|DansGame|FrankerZ|HeyGuys|Jebaited|Kappa|KappaPride|KEKW|Kreygasm|LUL|LULW"
    r"|monkaS|NotLikeThis|OMEGALUL|Pog|PogChamp|PogU|ResidentSleeper|Sadge|SeemsGood|TriHard|TwitchUnity|VoHiYo"
    r")(?![\w'-])"
)
EMOJI = re.compile(
    r"[\u200d\u2600-\u27bf\u2b00-\u2bff\ufe0f\U0001f000-\U0001faff]"
    r"|(?<![\w:]):[a-z_+][a-z0-9_+-]*:(?![\w:])"
)
LINE_MARKUP = re.compile(r"^[ \t]*(?:#{1,6}[ \t]+|>[ \t]*|[-*+][ \t]+|\d+\.[ \t]+)+", re.MULTILINE)
HTML_TAG = re.compile(
    r"</?(?i:a|b|big|blockquote|br|code|del|div|em|font|h[1-6]|i|img|ins|li|mark|ol|p|pre|s|small|span|strong|sub|sup"
    r"|table|td|th|tr|u|ul)(?![\w-])(?:\s+[\w:-]+=(?:\"[^\"]*\"|'[^']*'|[^\s\"'<>]+))*\s*/?>"
)
EMPHASIS = re.compile(r"`+|\*{2,}|(?<![\w*])\*(?=\S)|(?<=\S)\*(?![\w*])|~~|(?<!\w)_+|_+(?!\w)")
MENTION = re.compile(r"(?<![\w.])@(?=\w)")
SENTENCE_END = re.compile(r"(?<=[.!?…])\s+|\n")


def clean_up(text: str) -> str:
    """Return what may be read of a text, or raise with the reason why nothing of it may be."""
    linked = text
    for link in TITLED_LINKS:
        linked = link.sub(lambda found: found["title"], linked)
    everything = _without_markup(linked)
    remaining = HOST_NAME.sub(_unless_bare, _marked(everything)).replace(LEFT_OUT, " ")
    if KEY_PREFIX.search(text) or KEY_PREFIX.search(everything) or any(map(_is_mixed_run, remaining.split())):
        raise ToolError(LOOKS_LIKE_A_KEY)

    readable = CODE_BLOCK.sub("\n", linked)
    readable = "\n".join(line for line in readable.splitlines() if "|" not in line)
    readable = HOST_NAME.sub(_unless_a_product, _marked(_without_markup(readable)))
    sentences = [" ".join(sentence.split()) for sentence in SENTENCE_END.split(readable) if LEFT_OUT not in sentence]
    spoken = _shortened([sentence for sentence in sentences if any(character.isalnum() for character in sentence)])
    if not spoken:
        raise ToolError(NOTHING_TO_SAY)
    return spoken


def _without_markup(text: str) -> str:
    for markup in (LINE_MARKUP, HTML_TAG, EMOTES, EMOJI, EMPHASIS, MENTION):
        text = markup.sub("", text)
    return text


def _marked(text: str) -> str:
    for pattern in UNREADABLE:
        text = pattern.sub(LEFT_OUT, text)
    return text


def _unless_bare(found: re.Match) -> str:
    return LEFT_OUT if found["rest"] else found[0]


def _unless_a_product(found: re.Match) -> str:
    return found[0] if found["host"].lower() in PRODUCT_NAMES and not found["rest"] else LEFT_OUT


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
