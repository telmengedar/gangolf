"""The sound outputs of PipeWire."""

from dataclasses import dataclass

from gangolf_audio.sources import pipewire_objects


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


def list_outputs() -> list[Output]:
    """Return all outputs, sound devices first."""
    outputs = []
    for item in pipewire_objects():
        properties = (item.get("info") or {}).get("props") or {}
        if properties.get("media.class") in ("Audio/Sink", "Audio/Sink/Virtual"):
            name = properties["node.name"]
            description = properties.get("node.description", name)
            outputs.append(Output(name, description, "device.id" in properties))
    return sorted(outputs, key=lambda output: (not output.is_device, output.description))
