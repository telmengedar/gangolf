from pathlib import Path

import pytest

from gangolf_audio.config import load_configuration
from gangolf_audio.names import adds_name, contains_name, correct_names

NAMES = ["Gangolf", "Selene", "DiVoid", "OBS"]


@pytest.mark.parametrize(
    ("listed", "plain"),
    [
        ("Start the build, Gangolf.", "Start the build."),
        ("Gangolf", ""),
        ("I asked Gangolf about it", "I ask about it"),
        ("Selenes Aufgabe ist fertig", "Aufgabe ist fertig"),
        ("Tell Gangolf and Selene", "Tell gang off and"),
        ("Gangolf Gangolf hello", "Gangolf hello"),
    ],
)
def test_adds_name_when_plain_text_has_no_word_there_is_true(listed: str, plain: str) -> None:
    assert adds_name(listed, plain, NAMES)


@pytest.mark.parametrize(
    ("listed", "plain"),
    [
        ("Hey Gangolf, hello", "Hey gang off, hello"),
        ("Hey Gangolf, hello", "Hey Gandalf, hello"),
        ("Put it into DiVoid", "Put it into the void"),
        ("Gangolf, start.", "gangolf start"),
        ("Start the big build, Selene", "Start the build, Selene"),
    ],
)
def test_adds_name_when_name_replaces_words_is_false(listed: str, plain: str) -> None:
    assert not adds_name(listed, plain, NAMES)


def test_adds_name_when_name_of_two_words_replaces_one_is_false() -> None:
    assert not adds_name("ask Open Broadcaster now", "ask openbroadcaster now", ["Open Broadcaster"])


@pytest.mark.parametrize(("text", "expected"), [("the obs window", True), ("I observe it", False), ("", False)])
def test_contains_name_when_given_text_matches_whole_words(text: str, expected: bool) -> None:
    assert contains_name(text, NAMES) is expected


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("Ask the Devoid-User about DevOrd.", "Ask the DiVoid-User about DiVoid."),
        ("Open devoid 17 and look", "Open DiVoid 17 and look"),
        ("Devoid often helps, Devoid, and Devoid.", "DiVoid often helps, DiVoid, and DiVoid."),
        ("Frag Gengolf, GangGov oder Gangov", "Frag Gangolf, Gangolf oder Gangolf"),
        ("Gang of Audio is open, Gang of.", "Gangolf Audio is open, Gangolf."),
        ("Game of Audio, Game of Audio Compare", "Gangolf Audio, Gangolf Audio Compare"),
        ("Celine reads it. Ask Celine, Celine öffnet 2", "Selene reads it. Ask Selene, Selene öffnet 2"),
        ("Celine lets us in, Celine vanished", "Selene lets us in, Selene vanished"),
    ],
)
def test_correct_names_when_given_the_default_corrections_repairs_names(
    text: str, expected: str, tmp_path: Path
) -> None:
    assert correct_names(text, load_configuration(tmp_path / "config.toml").corrections) == expected


@pytest.mark.parametrize(
    "text",
    [
        "A room devoid of light. Devoid of light.",
        "Devoid, of course, of sense. Devoid entirely of sense.",
        "It was completely devoid. It was devoid, of course, of sense.",
        "A gang of Romans, Gang of thieves, Gang of 16, Gang of...",
        "Gang of Three, Gang of Four, Gang of Five, Gang of Six, Gang of Seven, Gang of Eight",
        "Gang of New York, Gang of Audiobook readers",
        "Game of Thrones, a game of Audio, Game of chess, Game of.",
        "Celine Dion, Celine Özdemir, Celine Šimić, Celine-Marie",
        "Celine de Vries, Celine van Dam, Celine von Berg, Celine la Roche",
        "Devoids, Gangovs and McCeline",
    ],
)
def test_correct_names_when_given_the_default_corrections_keeps_cases_of_doubt(text: str, tmp_path: Path) -> None:
    assert correct_names(text, load_configuration(tmp_path / "config.toml").corrections) == text


def test_correct_names_when_a_spelling_has_alternatives_replaces_whole_words_only() -> None:
    assert correct_names("one, oneself, two, untwo", {"one|two": "X"}) == "X, oneself, X, untwo"


@pytest.mark.parametrize("spelling", ["(?=Audio)", "x*", "a|"])
def test_correct_names_when_a_spelling_matches_nothing_inserts_no_name(spelling: str) -> None:
    assert correct_names("Open, Audio.", {spelling: "X"}) == "Open, Audio."


def test_correct_names_when_a_name_has_a_backslash_inserts_it_unchanged() -> None:
    assert correct_names("ask one or two", {"one|two": "C\\1"}) == "ask C\\1 or C\\1"
