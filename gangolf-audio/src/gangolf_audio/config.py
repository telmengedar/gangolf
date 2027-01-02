"""The configuration file."""

import json
import re
import tomllib
from dataclasses import dataclass
from pathlib import Path

from gangolf_audio.errors import ToolError
from gangolf_audio.models import MODELS
from gangolf_audio.names import misheard
from gangolf_audio.speech_models import SPEECH_MODELS

LANGUAGES = ("auto", "de", "en")
SPOKEN_LANGUAGES = ("de", "en")
TARGET_SETTINGS = {"name": str, "key": str, "kind": str, "address": str}
KIND_SETTINGS = {"divoid": {"recipient": int, "subject": str}, "gangolf": {}}
ADDRESS = re.compile(r"https?://[\w-]{1,63}(\.[\w-]{1,63})*(:(?P<port>[0-9]+))?(/[\w.~%/-]*)?", re.ASCII)
LAST_PORT = 65_535

DEFAULT_CONFIGURATION = """\
model = "cohere-transcribe-2.0"
language = "auto"
names = ["Gangolf", "Selene", "DiVoid", "OBS"]
microphone = ""
keep_recordings = false
play_on = ""

[voices.Selene]
en = { model = "pokka", voice = "en-gb-f" }
de = { model = "pokka", voice = "en-gb-f" }

[voices.Gangolf]
en = { model = "pokka", voice = "en-us-m2" }
de = { model = "pokka", voice = "de" }

[pronunciations]
DiVoid = "dˈivɔɪd"
"Pull Request" = ""
Retry = ""
mergen = "mˈɜɹdʒən"

[corrections]
'Devoid(?!,? ([a-z]+ )?of )' = "DiVoid"
'devoid(?= [0-9])' = "DiVoid"
DevOrd = "DiVoid"
Gengolf = "Gangolf"
GangGov = "Gangolf"
Gangov = "Gangolf"
'Gang of(?= Audio\\b|[,.!?](?!\\.))' = "Gangolf"
'Game of(?= Audio\\b)' = "Gangolf"
'Celine(?![- ]([^a-zäöü0-9]|(de|di|la|le|van|von) ))' = "Selene"

[[targets]]
name = "Selene"
key = "F8"
kind = "divoid"
address = "https://divoid.mamgo.io/api"
recipient = 2
subject = "[teams] voice"

[[targets]]
name = "Gangolf"
key = "F9"
kind = "gangolf"
address = "http://gangolf:8092/api"
"""


@dataclass(frozen=True)
class Target:
    """A receiver of speech, the key that selects it and the server that takes its lines."""

    name: str
    key: str
    kind: str
    address: str
    recipient: int = 0
    subject: str = ""


@dataclass(frozen=True)
class Voice:
    """A speech model and one of its voices."""

    model: str
    voice: str


@dataclass(frozen=True)
class Configuration:
    """The settings of the tool."""

    model: str
    language: str
    names: list[str]
    corrections: dict[str, str]
    microphone: str
    keep_recordings: bool
    voices: dict[str, dict[str, Voice]]
    pronunciations: dict[str, str]
    play_on: str
    targets: list[Target]


def forced_language(setting: str) -> str | None:
    """Return the language the model must use, or None if it recognises the language."""
    return None if setting == "auto" else setting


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
    if not all(_is_correction(heard, name) for heard, name in settings["corrections"].items()):
        raise ToolError(f"{path}: corrections must be pairs of a regular expression and a name")
    if not all(term and isinstance(sounds, str) for term, sounds in settings["pronunciations"].items()):
        raise ToolError(f"{path}: pronunciations must be pairs of a term and its English sounds")
    voices = {name: _voices(path, name, table) for name, table in settings["voices"].items()}
    targets = _targets(path, settings["targets"], defaults["targets"])
    return Configuration(**(settings | {"voices": voices, "targets": targets}))


def _voices(path: Path, name: str, table: object) -> dict[str, Voice]:
    if not isinstance(table, dict) or not table.keys() <= set(SPOKEN_LANGUAGES):
        raise ToolError(f"{path}: the voices of {name} are set for {' and '.join(SPOKEN_LANGUAGES)}")
    return {language: _voice(path, name, voice) for language, voice in table.items()}


def _voice(path: Path, name: str, table: object) -> Voice:
    if not isinstance(table, dict) or table.keys() != {"model", "voice"}:
        raise ToolError(f"{path}: the voice of {name} needs model and voice, and nothing else")
    if table["model"] not in list(SPEECH_MODELS):
        raise ToolError(f"{path}: the model of the voice of {name} must be one of {', '.join(SPEECH_MODELS)}")
    voices = SPEECH_MODELS[table["model"]].voices
    if table["voice"] not in voices:
        raise ToolError(f"{path}: a voice of {table['model']} must be one of {', '.join(voices)}")
    return Voice(**table)


def _is_correction(heard: str, name: object) -> bool:
    try:
        pattern = misheard(heard)
    except (re.error, OverflowError):
        return False
    return isinstance(name, str) and not pattern.fullmatch("")


def store_setting(path: Path, setting: str, value: str) -> None:
    """Change one text setting in the configuration file and keep everything else."""
    line = f"{setting} = {json.dumps(value, ensure_ascii=False)}"
    written = path.read_text(encoding="utf-8")
    pattern = re.compile(rf"^[ \t]*{setting}[ \t]*=.*$", re.MULTILINE)
    changed, count = pattern.subn(lambda _: line, written, count=1)
    path.write_text(changed if count else f"{line}\n{written}", encoding="utf-8")


def _targets(path: Path, tables: list[dict], defaults: list[dict]) -> list[Target]:
    targets = [_target(path, table, defaults) for table in tables]
    if not targets:
        raise ToolError(f"{path}: targets must have at least one target")
    if len({target.key for target in targets}) < len(targets):
        raise ToolError(f"{path}: two targets use the same key")
    if len({target.name for target in targets}) < len(targets):
        raise ToolError(f"{path}: two targets have the same name")
    return targets


def _target(path: Path, table: dict, defaults: list[dict]) -> Target:
    if not isinstance(table, dict):
        raise ToolError(f"{path}: targets must look like the default ones")
    settings = table
    if "kind" not in table:
        settings = next((default for default in defaults if default["name"] == table.get("name")), {}) | table
    if settings.get("kind") not in list(KIND_SETTINGS):
        raise ToolError(f"{path}: the kind of a target must be one of {', '.join(KIND_SETTINGS)}")

    expected = TARGET_SETTINGS | KIND_SETTINGS[settings["kind"]]
    if settings.keys() != expected.keys() or not all(
        type(settings[setting]) is expected[setting] and settings[setting] for setting in expected
    ):
        raise ToolError(f"{path}: a target of kind {settings['kind']} needs {', '.join(expected)}, and nothing else")
    if not _is_address(settings["address"]):
        raise ToolError(f"{path}: the address of {settings['name']} must look like http://server:8092/api")
    return Target(**settings)


def _is_address(text: str) -> bool:
    address = ADDRESS.fullmatch(text)
    return address is not None and int(address["port"] or 0) <= LAST_PORT
