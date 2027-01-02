"""The configuration file."""

import tomllib
from dataclasses import dataclass
from pathlib import Path

from gangolf_audio.errors import ToolError
from gangolf_audio.models import MODELS

LANGUAGES = ("auto", "de", "en")

DEFAULT_CONFIGURATION = """\
model = "qwen3-asr-1.7b"
language = "auto"
names = ["Gangolf", "Selene", "DiVoid", "OBS"]
microphone = ""
keep_recordings = false

[[targets]]
name = "Selene"
key = "F8"

[[targets]]
name = "Gangolf"
key = "F9"
"""


@dataclass(frozen=True)
class Target:
    """A receiver of speech and the key that selects it."""

    name: str
    key: str


@dataclass(frozen=True)
class Configuration:
    """The settings of the tool."""

    model: str
    language: str
    names: list[str]
    microphone: str
    keep_recordings: bool
    targets: list[Target]


def load_configuration(path: Path) -> Configuration:
    """Read the configuration file, writing it with defaults if it is missing."""
    if not path.exists():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(DEFAULT_CONFIGURATION, encoding="utf-8")
    try:
        written = tomllib.loads(path.read_text(encoding="utf-8"))
    except (tomllib.TOMLDecodeError, UnicodeDecodeError) as error:
        raise ToolError(f"{path} is not valid: {error}") from error

    defaults = tomllib.loads(DEFAULT_CONFIGURATION)
    unknown = written.keys() - defaults.keys()
    if unknown:
        raise ToolError(f"{path} has unknown settings: {', '.join(sorted(unknown))}")

    settings = defaults | written
    for setting, value in settings.items():
        if type(value) is not type(defaults[setting]):
            raise ToolError(f"{path}: {setting} must look like the default {defaults[setting]!r}")
    if settings["model"] not in MODELS:
        raise ToolError(f"{path}: model must be one of {', '.join(MODELS)}")
    if settings["language"] not in LANGUAGES:
        raise ToolError(f"{path}: language must be one of {', '.join(LANGUAGES)}")
    if not all(isinstance(name, str) for name in settings["names"]):
        raise ToolError(f"{path}: names must be a list of texts")
    return Configuration(**(settings | {"targets": _targets(path, settings["targets"])}))


def _targets(path: Path, tables: list[dict[str, str]]) -> list[Target]:
    try:
        targets = [Target(**table) for table in tables]
    except TypeError as error:
        raise ToolError(f"{path}: each target needs a name and a key, and nothing else") from error
    if not targets or not all(isinstance(text, str) and text for target in targets for text in (target.name, target.key)):
        raise ToolError(f"{path}: each target needs a name and a key, and nothing else")
    if len({target.key for target in targets}) < len(targets):
        raise ToolError(f"{path}: two targets use the same key")
    return targets
