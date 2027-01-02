"""The sound sources of PipeWire, the sound system that programs share."""

import json
import re
import subprocess
from dataclasses import dataclass

from gangolf_audio.display import COMMAND
from gangolf_audio.errors import ToolError

ANSWER_SECONDS = 10
SYSTEM_DEFAULT = ("", "pipewire", "default")
PORTAUDIO_NAME = re.compile(r"(?P<card>.+): .* \(hw:\d+,\d+\)")


@dataclass(frozen=True)
class Source:
    """A microphone, or something that only looks like one to other programs."""

    name: str
    description: str
    card: str
    is_microphone: bool

    @property
    def label(self) -> str:
        """The description, with a note if this is not a microphone."""
        return self.description if self.is_microphone else f"{self.description} (effect or virtual, no microphone)"


def list_sources() -> list[Source]:
    """Return all sources, microphones first."""
    return _sources(pipewire_objects())


def find_source(wanted: str) -> Source:
    """Return the source with the wanted name, or the default input of the system, whatever it is."""
    objects = pipewire_objects()
    sources = _sources(objects)
    if wanted in SYSTEM_DEFAULT:
        default = _default_name(objects)
        if default in _output_names(objects):
            raise ToolError(
                f"the default input of the system is the output {default}, recording it would hear the voices. "
                f"Choose a microphone with: {COMMAND} microphone"
            )
        unknown = Source(default, "default input of the system", "", True)
        return next((source for source in sources if source.name == default), unknown)

    microphones = [source for source in sources if source.is_microphone]
    choose = f"Choose one with: {COMMAND} microphone"
    portaudio_name = PORTAUDIO_NAME.fullmatch(wanted)
    text = (portaudio_name["card"] if portaudio_name else wanted).casefold()
    exact = [source for source in sources if text in (source.description.casefold(), source.name.casefold())]
    found = (
        [source for source in exact if source.is_microphone]
        or exact
        or [source for source in microphones if text in f"{source.description}\n{source.card}".casefold()]
    )
    if not found:
        raise ToolError(f"no connected microphone has the name {wanted!r}. {_listed(microphones)}. {choose}")
    if len(found) > 1:
        raise ToolError(f"{wanted!r} fits more than one microphone. {_listed(found)}. {choose}")
    return found[0]


def _listed(sources: list[Source]) -> str:
    return f"There are: {', '.join(source.description for source in sources) or 'none'}"


def pipewire_objects() -> list[dict]:
    """Return what PipeWire has at this moment."""
    try:
        answer = subprocess.run(["pw-dump"], capture_output=True, timeout=ANSWER_SECONDS, check=True)
    except FileNotFoundError as error:
        raise ToolError("PipeWire is missing, this tool needs it to share the sound devices") from error
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
        raise ToolError("PipeWire, the sound system, does not answer") from error
    return json.loads(answer.stdout)


def _sources(objects: list[dict]) -> list[Source]:
    sources = []
    for item in objects:
        properties = (item.get("info") or {}).get("props") or {}
        if properties.get("media.class") in ("Audio/Source", "Audio/Source/Virtual"):
            name = properties["node.name"]
            sources.append(
                Source(
                    name,
                    properties.get("node.description", name),
                    properties.get("api.alsa.card.name", ""),
                    "device.id" in properties,
                )
            )
    return sorted(sources, key=lambda source: (not source.is_microphone, source.description))


def _output_names(objects: list[dict]) -> list[str]:
    properties = [(item.get("info") or {}).get("props") or {} for item in objects]
    return [shown["node.name"] for shown in properties if shown.get("media.class", "").startswith("Audio/Sink")]


def _default_name(objects: list[dict]) -> str:
    for item in objects:
        for entry in item.get("metadata", []):
            if entry["key"] == "default.audio.source":
                return entry["value"]["name"]
    return ""
