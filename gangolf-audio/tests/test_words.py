import pytest

from gangolf_audio.words import count_errors, to_words


@pytest.mark.parametrize(
    ("reference", "heard"),
    [
        ("Das Boot fährt noch einmal.", "das boot fährt nochmal"),
        ("Noch mal von vorn", "noch einmal von vorn"),
        ("Ein Add-on, bitte", "Ein Addon bitte"),
        ("Ein Addon", "ein Add on"),
        ("Die Audio Datei", "Die Audiodatei"),
        ("Push to talk", "Push-to-talk"),
        ("Z.B. 8Gig, evtl. mehr", "zum Beispiel acht GB eventuell mehr"),
        ("Die Straße", "die Strasse"),
        ("Geht's los?", "Gehts los"),
        ("Platz 25-30", "Platz 25, 30"),
    ],
)
def test_count_errors_when_only_the_spelling_differs_returns_zero(reference: str, heard: str) -> None:
    assert count_errors(to_words(reference), to_words(heard)) == 0


@pytest.mark.parametrize(
    ("heard", "errors"),
    [
        ("der rote Ball rollt", 0),
        ("der blaue Ball rollt", 1),
        ("der Ball rollt", 1),
        ("der rote rote Ball rollt", 1),
        ("rollt der rote Ball", 2),
        ("", 4),
    ],
)
def test_count_errors_when_words_differ_counts_each_one(heard: str, errors: int) -> None:
    assert count_errors(to_words("Der rote Ball rollt."), to_words(heard)) == errors
