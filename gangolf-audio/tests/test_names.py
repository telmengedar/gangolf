import pytest

from gangolf_audio.names import adds_name, contains_name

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
