"""The sound outputs of PipeWire, among them one virtual output for each voice."""

import json
import subprocess
from dataclasses import dataclass
from pathlib import Path

from gangolf_audio.errors import ToolError
from gangolf_audio.sources import pipewire_objects

FACTORY = "adapter"
LOWEST_PRIORITY = 1
ANSWER_SECONDS = 10
FILE_NOTE = "# Written by gangolf-audio outputs. The next run replaces this file."


@dataclass(frozen=True)
class Output:
    """Something sound can be played on."""

    name: str
    description: str
    is_device: bool

    @property
    def label(self) -> str:
        """The description, with a note if this is no sound device."""
        return self.description if self.is_device else f"{self.description} (effect or virtual, no device)"


def voice_output(speaker: str) -> str:
    """Return the name of the virtual output of a speaker."""
    return f"voice-{speaker.casefold()}"


def list_outputs() -> list[Output]:
    """Return all outputs, sound devices first."""
    outputs = []
    for item in pipewire_objects():
        properties = (item.get("info") or {}).get("props") or {}
        if properties.get("media.class") == "Audio/Sink":
            name = properties["node.name"]
            description = properties.get("node.description", name)
            outputs.append(Output(name, description, "device.id" in properties))
    return sorted(outputs, key=lambda output: (not output.is_device, output.description))


def create_outputs(speakers: list[str], configuration_file: Path) -> None:
    """Create the missing voice outputs now, and write the PipeWire file that creates all of them at every login."""
    present = {output.name for output in list_outputs()}
    voices = [
        {
            "factory.name": "support.null-audio-sink",
            "node.name": voice_output(speaker),
            "node.description": f"Voice {speaker}",
            "media.class": "Audio/Sink",
            "audio.position": ["FL", "FR"],
            "priority.session": LOWEST_PRIORITY,
            "object.linger": True,
        }
        for speaker in speakers
    ]
    objects = [{"factory": FACTORY, "args": voice} for voice in voices]
    configuration_file.parent.mkdir(parents=True, exist_ok=True)
    content = f"{FILE_NOTE}\ncontext.objects = {json.dumps(objects, indent=2)}\n"
    configuration_file.write_text(content, encoding="utf-8")
    for voice in voices:
        if voice["node.name"] not in present:
            _create(voice)


def _create(voice: dict) -> None:
    try:
        subprocess.run(
            ["pw-cli", "create-node", FACTORY, json.dumps(voice)],
            capture_output=True,
            timeout=ANSWER_SECONDS,
            check=True,
        )
    except subprocess.SubprocessError as error:
        raise ToolError(f"{voice['node.description']} could not be created: {error}") from error
