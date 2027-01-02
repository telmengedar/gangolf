import pytest

from gangolf_audio.language import language_of


@pytest.mark.parametrize(
    ("text", "language"),
    [
        ("Die Tests von Gangolf sind grün, und der Pull Request ist fertig.", "de"),
        ("The tests are green and the pull request is ready.", "en"),
        ("DiVoid Gangolf Selene", "en"),
        ("ist the", "en"),
    ],
)
def test_language_of_when_a_text_is_given_takes_the_one_with_more_common_words(text: str, language: str) -> None:
    assert language_of(text) == language
