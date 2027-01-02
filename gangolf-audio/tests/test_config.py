from pathlib import Path

import pytest

from gangolf_audio.config import Target, Voice, load_configuration, store_setting
from gangolf_audio.errors import ToolError
from gangolf_audio.names import correct_names

GANGOLF = '[[targets]]\nname = "A"\nkey = "F7"\nkind = "gangolf"\naddress = "http://a:1/api"\n'


def test_load_configuration_when_missing_writes_the_defaults(tmp_path: Path) -> None:
    path = tmp_path / "gangolf-audio" / "config.toml"

    configuration = load_configuration(path)

    assert path.exists()
    assert load_configuration(path) == configuration
    assert configuration.model == "cohere-transcribe-2.0"
    assert configuration.corrections["Gengolf"] == "Gangolf"
    assert configuration.keep_recordings is False
    assert configuration.voices == {
        "Selene": {"en": Voice("pokka", "en-gb-f"), "de": Voice("pokka", "en-gb-f")},
        "Gangolf": {"en": Voice("pokka", "en-us-m2"), "de": Voice("pokka", "de")},
    }
    assert configuration.pronunciations["DiVoid"] == "dˈivɔɪd"
    assert configuration.play_on == ""
    assert configuration.targets == [
        Target("Selene", "F8", "divoid", "https://divoid.mamgo.io/api", 2, "[teams] voice"),
        Target("Gangolf", "F9", "gangolf", "http://gangolf:8092/api"),
    ]


def test_load_configuration_when_written_before_corrections_keeps_its_model_and_gets_them(tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text('model = "whisper-large-v3-turbo"\nnames = ["DiVoid"]\n')

    configuration = load_configuration(path)

    assert (configuration.model, configuration.names) == ("whisper-large-v3-turbo", ["DiVoid"])
    assert configuration.corrections["Gengolf"] == "Gangolf"


def test_load_configuration_when_settings_are_left_out_uses_defaults_for_them(tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text('names = []\n[[targets]]\nname = "Selene"\nkey = "Pause"\n')

    configuration = load_configuration(path)

    assert configuration.names == []
    assert configuration.targets == [
        Target("Selene", "Pause", "divoid", "https://divoid.mamgo.io/api", 2, "[teams] voice")
    ]
    assert configuration.language == "auto"


@pytest.mark.parametrize(
    ("written", "message"),
    [
        ("model = ", "is not valid"),
        ("keep_recording = true", "unknown settings: keep_recording"),
        ('keep_recordings = "yes"', "keep_recordings must look like the default False"),
        ('model = "other"', "model must be one of qwen3-asr-1.7b, whisper-large-v3-turbo, cohere-transcribe-2.0"),
        ('language = "fr"', "language must be one of auto, de, en"),
        ("names = [1]", "names must be a list of texts"),
        ("voices = []", "voices must look like the default"),
        ('voices = { Selene = "F3" }', "the voices of Selene are set for de and en"),
        ('voices = { Selene = { fr = { model = "pokka", voice = "de" } } }', "are set for de and en"),
        ('voices = { Selene = { de = "de" } }', "the voice of Selene needs model and voice, and nothing else"),
        ('voices = { Selene = { de = { voice = "de" } } }', "the voice of Selene needs model and voice"),
        ('voices = { Selene = { de = { model = "pokka", voice = "de", speed = 2 } } }', "and nothing else"),
        ('voices = { Selene = { de = { model = "other", voice = "de" } } }', "of Selene must be one of pokka"),
        ('voices = { Selene = { de = { model = 1, voice = "de" } } }', "of Selene must be one of pokka"),
        ('voices = { Selene = { de = { model = "pokka", voice = "F3" } } }', "a voice of pokka must be one of de, en-"),
        ('pronunciations = { DiVoid = 1 }', "pronunciations must be pairs of a term and its English sounds"),
        ('pronunciations = { "" = "a" }', "pronunciations must be pairs of a term and its English sounds"),
        ("corrections = []", "corrections must look like the default"),
        ("corrections = { Devoid = 1 }", "corrections must be pairs of a regular expression and a name"),
        ('corrections = { "" = "DiVoid" }', "corrections must be pairs of a regular expression and a name"),
        ('corrections = { "(" = "DiVoid" }', "corrections must be pairs of a regular expression and a name"),
        ("corrections = { '(?i)devoid' = 'DiVoid' }", "corrections must be pairs of a regular expression and a name"),
        ("corrections = { '(?x)devoid' = 'DiVoid' }", "corrections must be pairs of a regular expression and a name"),
        ("corrections = { 'a)|(?:b' = 'DiVoid' }", "corrections must be pairs of a regular expression and a name"),
        ("corrections = { 'x*' = 'DiVoid' }", "corrections must be pairs of a regular expression and a name"),
        ("corrections = { 'a|' = 'DiVoid' }", "corrections must be pairs of a regular expression and a name"),
        ("corrections = { 'a{99999999999}' = 'DiVoid' }", "corrections must be pairs of a regular expression"),
        ("targets = []", "targets must have at least one target"),
        ("targets = [1]", "targets must look like the default ones"),
        ('[[targets]]\nname = "A"\nkey = "F8"', "the kind of a target must be one of divoid, gangolf"),
        (GANGOLF.replace('"gangolf"', '"slack"'), "the kind of a target must be one of divoid, gangolf"),
        (GANGOLF.replace('"gangolf"', '"divoid"'), "needs name, key, kind, address, recipient, subject"),
        (GANGOLF + "recipient = 2\n", "a target of kind gangolf needs name, key, kind, address, and nothing else"),
        (GANGOLF.replace('"F7"', "7"), "a target of kind gangolf needs name, key, kind, address"),
        (GANGOLF.replace('"F7"', '""'), "a target of kind gangolf needs name, key, kind, address"),
        ('[[targets]]\nname = "Selene"\nrecipient = "2"', "a target of kind divoid needs"),
        (GANGOLF.replace("http://", ""), "the address of A must look like"),
        (GANGOLF.replace("http://a", "http://"), "the address of A must look like"),
        (GANGOLF.replace(":1", ":port"), "the address of A must look like"),
        (GANGOLF.replace("/api", "/a pi"), "the address of A must look like"),
        (GANGOLF.replace("/api", "/äpi"), "the address of A must look like"),
        (GANGOLF.replace("/api", "/api?a=b"), "the address of A must look like"),
        (GANGOLF.replace("http://a", "http://a..b"), "the address of A must look like"),
        (GANGOLF.replace("http://a", "http://" + "a" * 64), "the address of A must look like"),
        (GANGOLF.replace(":1", ":65536"), "the address of A must look like"),
        (GANGOLF + GANGOLF.replace('"A"', '"B"'), "two targets use the same key"),
        (GANGOLF + GANGOLF.replace('"F7"', '"F8"'), "two targets have the same name"),
    ],
)
def test_load_configuration_when_a_setting_is_wrong_names_it(written: str, message: str, tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text(written)

    with pytest.raises(ToolError, match=message):
        load_configuration(path)


def test_load_configuration_when_a_spelling_ignores_case_inside_a_group_accepts_it(tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text("corrections = { '(?i:devoid)' = 'DiVoid' }")

    assert correct_names("DEVOID devoid", load_configuration(path).corrections) == "DiVoid DiVoid"


def test_load_configuration_when_an_address_holds_a_password_does_not_repeat_it(tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text(GANGOLF.replace("http://a", "http://user:SECRET@a"))

    with pytest.raises(ToolError) as refused:
        load_configuration(path)

    assert str(refused.value) == f"{path}: the address of A must look like http://server:8092/api"


@pytest.mark.parametrize("address", ["http://192.168.0.2:8092/api", "https://divoid.mamgo.io/api/", "http://gangolf"])
def test_load_configuration_when_an_address_is_usable_keeps_it(address: str, tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text(GANGOLF.replace("http://a:1/api", address))

    assert load_configuration(path).targets[0].address == address


@pytest.mark.parametrize("before", ['microphone = "SC450USB: USB Audio (hw:2,0)" # old\n', "microphone=''\n", ""])
def test_store_setting_when_a_file_exists_changes_only_that_setting(before: str, tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    rest = f"# my microphone = notes\nkeep_recordings = true\n{GANGOLF}"
    path.write_text(before + rest, encoding="utf-8")

    store_setting(path, "microphone", 'Désk \\1 "Mic"')

    assert load_configuration(path).microphone == 'Désk \\1 "Mic"'
    assert path.read_text(encoding="utf-8").split("\n", 1)[1] == rest
