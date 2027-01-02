import pytest

from gangolf_audio.cleanup import clean_up
from gangolf_audio.errors import ToolError


@pytest.mark.parametrize(
    "text",
    [
        "The key is sk-abcdefgh12345 for now.",
        "Nimm ghp_abcdefghijklmnop bitte.",
        "Token: Zm9vYmFyYmF6cXV4cXV4eno1 and that is all.",
        "Der Schlüssel ist 7f3a9c2b1d8e4f6a0b5c und geht.",
        "KEYID123.SECRETSECRET456",
        "```\napi_key = a1b2c3d4e5f6a1b2c3d4e5\n```\nDone.",
        "Open https://example.com/x?token=ghp_abcdefghijklmnop now.",
    ],
)
def test_clean_up_when_a_text_looks_like_it_holds_a_key_refuses_all_of_it(text: str) -> None:
    with pytest.raises(ToolError, match="^looks like a key$"):
        clean_up(f"This is harmless. {text}")


@pytest.mark.parametrize(
    "address",
    [
        "https://github.com/maker/tool/pull/90",
        "www.example.org",
        "divoid.mamgo.io/api-keys",
        "github.com",
        "192.168.1.20:8092",
        "fe80::1ff:fe23:4567:890a",
        "toni@example.com",
        "/etc/pipewire/pipewire.conf",
        "~/.config/gangolf-audio/config.toml",
        "src/gangolf_audio/cli.py",
        "a/b/c",
        "C:\\Users\\toni\\notes.txt",
        "<https://example.com/x>",
    ],
)
@pytest.mark.parametrize(
    ("before", "after"),
    [("The tests are green.", "Merge it."), ("Die Tests sind grün.", "Wir können mergen.")],
)
def test_clean_up_when_a_sentence_holds_an_address_or_path_leaves_the_sentence_out(
    address: str, before: str, after: str
) -> None:
    assert clean_up(f"{before} Look at {address} for it. {after}") == f"{before} {after}"


@pytest.mark.parametrize(
    ("text", "spoken"),
    [
        ("See [the pull request](https://github.com/a/b/pull/1) now.", "See the pull request now."),
        ("Schau in <https://example.com/x|die Notizen> rein.", "Schau in die Notizen rein."),
        ("Before.\n```python\nprint(1)\n```\nAfter.", "Before. After."),
        ("Davor.\n~~~\ncode\n~~~", "Davor."),
        ("Before.\n```\nnever closed", "Before."),
        ("Results:\n| name | count |\n|---|---|\n| a | 1 |\nDone.", "Results: Done."),
        ("## Heading\n- **bold** and _soft_ and `code`\n> 2. quoted", "Heading bold and soft and code quoted"),
        ("Great 🎉 work :tada: Kappa", "Great work"),
        ("Super ✅ gemacht LUL", "Super gemacht"),
        ("@gangolf said hi to @Selene.", "gangolf said hi to Selene."),
        ("A snake_case name stays.", "A snake_case name stays."),
    ],
)
def test_clean_up_when_a_text_has_markup_keeps_only_the_words(text: str, spoken: str) -> None:
    assert clean_up(text) == spoken


@pytest.mark.parametrize(
    "text",
    [
        "DiVoid has the pull request, pi is 3.14 and we are up 24/7.",
        "Die Donaudampfschifffahrtsgesellschaftskapitänsmütze und die Geschwindigkeitsbegrenzung bleiben.",
        "It is 12:30:45, z.B. heute, and/or tomorrow, German/English, at 100 km/h.",
        "Node.js and ASP.NET are fine, and so is Qwen3-TTS.",
    ],
)
def test_clean_up_when_a_text_is_ordinary_returns_it_unchanged(text: str) -> None:
    assert clean_up(text) == text


def test_clean_up_when_a_text_is_long_stops_at_the_last_full_sentence() -> None:
    sentence = "This sentence has exactly forty letters. "

    assert clean_up(sentence * 20) == (sentence * 14).strip()


def test_clean_up_when_the_first_sentence_is_too_long_stops_at_a_word() -> None:
    spoken = clean_up("word " * 200)

    assert spoken == ("word " * 120).strip()


@pytest.mark.parametrize("text", ["", "🎉 Kappa", "```\ncode\n```", "https://example.com", "..."])
def test_clean_up_when_nothing_is_left_says_so(text: str) -> None:
    with pytest.raises(ToolError, match="^nothing left to say$"):
        clean_up(text)
