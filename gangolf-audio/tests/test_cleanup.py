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


@pytest.mark.parametrize(
    "address",
    [
        "youtu.be/abc",
        "example.cloud/login",
        "example.xyz",
        "pooshit.nl/foo",
        "müller.versicherung",
        "example.XN--P1AI",
        "HTTPS://EXAMPLE.COM/x",
        "WWW.EXAMPLE.COM",
        "Https://gangolf.local/keys",
        "EXAMPLE.NET",
        "gangolf:8092/api",
        "gangolf:8092",
        "localhost:8080",
        "Localhost/host",
        "[::1]:8080",
        "fe80::dead:beef",
        "node.js/download",
        "**youtu**.be/abc",
        "`gangolf`:8092",
    ],
)
def test_clean_up_when_a_sentence_holds_a_web_address_of_any_ending_case_or_port_leaves_it_out(address: str) -> None:
    assert clean_up(f"Before it. Look at {address} now. After it.") == "Before it. After it."


@pytest.mark.parametrize(
    "block",
    [
        "```\npassword = hunter2\n```",
        "```password = hunter2```",
        "````\n```\npassword = hunter2\n```\n````",
        "~~~ password = hunter2 ~~~",
        "\n> ```\n> password = hunter2\n> ```\n",
        "\n- ```sh\n  password = hunter2\n  ```",
        "```\npassword | hunter2\n```",
    ],
)
def test_clean_up_when_a_code_block_stands_anywhere_reads_nothing_of_it_and_the_text_after_it(block: str) -> None:
    assert clean_up(f"Try this: {block} Done.") == "Try this: Done."


@pytest.mark.parametrize(
    "prefix",
    ["sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-", "xoxa-", "xoxb-", "xoxp-", "xoxr-",
     "xoxs-", "AKIA", "AIza", "hf_"],
)
def test_clean_up_when_a_text_holds_a_known_key_prefix_refuses_it(prefix: str) -> None:
    with pytest.raises(ToolError, match="^looks like a key$"):
        clean_up(f"Use {prefix}abcdefgh here.")


@pytest.mark.parametrize("text", ["Use sk-**abcdefgh** here.", "Use `AKIA`abcdefgh here."])
def test_clean_up_when_markup_splits_a_key_refuses_it(text: str) -> None:
    with pytest.raises(ToolError, match="^looks like a key$"):
        clean_up(text)


@pytest.mark.parametrize("run", ["a1b2c3d4e5f6a1b2c3d4", "abcdefghijklmnopqrs1"])
def test_clean_up_when_a_run_of_twenty_mixes_letters_and_digits_refuses_it(run: str) -> None:
    with pytest.raises(ToolError, match="^looks like a key$"):
        clean_up(f"Use {run} here.")


@pytest.mark.parametrize("run", ["a1b2c3d4e5f6a1b2c3d", "12345678901234567890", "abcdefghijklmnopqrst"])
def test_clean_up_when_a_run_is_short_or_of_one_kind_reads_it(run: str) -> None:
    assert clean_up(f"Use {run} here.") == f"Use {run} here."


def test_clean_up_when_a_text_has_exactly_the_longest_length_keeps_all_of_it() -> None:
    text = "word " * 119 + "ends."

    assert len(text) == 600
    assert clean_up(text) == text


@pytest.mark.parametrize(
    ("text", "spoken"),
    [
        ("<b>Bold</b> and <br/> <span class=\"x\">plain</span>.", "Bold and plain."),
        ("Read <a href=\"https://example.com\">the notes</a> now.", "Read the notes now."),
        ("2 * 3 = 6 and 2*3 too, but *this* and **that**.", "2 * 3 = 6 and 2*3 too, but this and that."),
    ],
)
def test_clean_up_when_a_text_has_tags_or_stars_keeps_words_and_sums(text: str, spoken: str) -> None:
    assert clean_up(text) == spoken


@pytest.mark.parametrize(
    "written",
    [
        "github.com-Seite",
        "...github.com",
        "youtu.be-Links",
        "example.xyz-Konto",
        "github.com_old",
        "Schau...example.xyz",
        "_https://gangolf/keys",
        "HTTPS://GANGOLF/x",
        "...192.168.1.20",
        "192.168.1.20_alt",
        "fe80::1_alt",
        "...gangolf:8092",
        "gangolf:8092er",
        "gangolf:80",
        "localhost_alt",
        "node.js:8080",
        "node.js.org",
    ],
)
def test_clean_up_when_something_touches_a_web_address_still_leaves_its_sentence_out(written: str) -> None:
    assert clean_up(f"Before it. Die {written} ist da. After it.") == "Before it. After it."


@pytest.mark.parametrize(
    "text",
    [
        "Die Node.js-Version und das ASP.NET-Projekt laufen.",
        "Schau...Node.js läuft.",
        "Warte...und dann z.B. um 12:30 weiter.",
        "if a<b and c>d then.",
    ],
)
def test_clean_up_when_text_only_resembles_an_address_or_tag_returns_it_unchanged(text: str) -> None:
    assert clean_up(text) == text


@pytest.mark.parametrize(
    ("text", "spoken"),
    [
        ("Before. ```\nx = '```'\npassword = hunter2\n``` After.", "Before. After."),
        ("```\npassword = hunter2```\nAfter.", "After."),
        ("before```x```after", "before after"),
    ],
)
def test_clean_up_when_a_fence_stands_inside_a_line_of_a_block_keeps_the_block_closed(text: str, spoken: str) -> None:
    assert clean_up(text) == spoken


@pytest.mark.parametrize(
    "text",
    ["See [the notes](https://example.com/?k=ghp_abcdefgh1).", "Use a1b2c3d4e5**f6a1b2c3d4** here."],
)
def test_clean_up_when_a_key_hides_in_a_link_target_or_markup_refuses_it(text: str) -> None:
    with pytest.raises(ToolError, match="^looks like a key$"):
        clean_up(text)


def test_clean_up_when_a_long_server_name_with_digits_has_a_path_leaves_the_sentence_out_and_refuses_nothing() -> None:
    assert clean_up("Done. Open build42.internal.example.com/status now.") == "Done."
