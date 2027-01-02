from pathlib import Path

import pytest

from gangolf_audio.config import Target, load_configuration
from gangolf_audio.errors import ToolError


def test_load_configuration_when_missing_writes_the_defaults(tmp_path: Path) -> None:
    path = tmp_path / "gangolf-audio" / "config.toml"

    configuration = load_configuration(path)

    assert path.exists()
    assert load_configuration(path) == configuration
    assert configuration.model == "qwen3-asr-1.7b"
    assert configuration.keep_recordings is False
    assert configuration.targets == [Target("Selene", "F8"), Target("Gangolf", "F9")]


def test_load_configuration_when_settings_are_left_out_uses_defaults_for_them(tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text('names = []\n[[targets]]\nname = "Selene"\nkey = "Pause"\n')

    configuration = load_configuration(path)

    assert configuration.names == []
    assert configuration.targets == [Target("Selene", "Pause")]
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
        ("targets = []", "each target needs a name and a key"),
        ('[[targets]]\nname = "Selene"', "each target needs a name and a key"),
        ('[[targets]]\nname = "Selene"\nkey = 8', "each target needs a name and a key"),
        ('[[targets]]\nname = "A"\nkey = "F8"\n[[targets]]\nname = "B"\nkey = "F8"', "two targets use the same key"),
    ],
)
def test_load_configuration_when_a_setting_is_wrong_names_it(written: str, message: str, tmp_path: Path) -> None:
    path = tmp_path / "config.toml"
    path.write_text(written)

    with pytest.raises(ToolError, match=message):
        load_configuration(path)
