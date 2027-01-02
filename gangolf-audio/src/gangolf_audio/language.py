"""The language of a text to be spoken."""

import re

GERMAN_WORDS = frozenset(
    "aber als am auch auf aus bei bin bis das dass dein dem den der des dich dir doch du ein eine einen einer er es "
    "für habe haben hat heute hier ich ihr im ist ja jetzt kann kein mein mich mir mit nach nicht noch nur oder "
    "schon sehr sich sie sind und uns von vor was weil wenn wer wie wir wird zu zum zur".split()
)
ENGLISH_WORDS = frozenset(
    "a about all am an and are as at be been but by can do for from had has have he her here his how i if is it its "
    "just me my no not now of on or our she so that the their them then there they this to very we were what when "
    "who why will with would you your".split()
)


def language_of(text: str) -> str:
    """Return de or en, whichever has more of its common words in the text, and en if neither has."""
    words = re.findall(r"[^\W\d_]+", text.casefold())
    german = sum(word in GERMAN_WORDS for word in words)
    english = sum(word in ENGLISH_WORDS for word in words)
    return "de" if german > english else "en"
