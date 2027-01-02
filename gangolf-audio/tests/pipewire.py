import json
import sys
from pathlib import Path

import pytest

RAW = "alsa_input.usb-SC450USB-00.mono-fallback"
BUILT_IN = "alsa_input.pci-0000_00_1f.3.analog-stereo"
EFFECT = "effect_output.voice"


def source(name: str, description: str, **properties: object) -> dict:
    """One source as pw-dump shows it."""
    shown = {"media.class": "Audio/Source", "node.name": name, "node.description": description}
    return {"type": "PipeWire:Interface:Node", "info": {"props": shown | properties}}


def default_source(name: str) -> dict:
    """The system default as pw-dump shows it."""
    values = {
        "default.configured.audio.sink": "configured speakers",
        "default.configured.audio.source": "configured microphone",
        "default.audio.sink": "other speakers",
        "default.audio.source": name,
    }
    entries = [
        {"subject": 0, "key": key, "type": "Spa:String:JSON", "value": {"name": value}} for key, value in values.items()
    ]
    return {"type": "PipeWire:Interface:Metadata", "metadata": entries}


def laptop(default: str) -> list[dict]:
    """A laptop with an effect chain, a USB microphone and a built-in one."""
    return [
        {"type": "PipeWire:Interface:Link", "info": None},
        source(EFFECT, "SC450USB Voice Effects", **{"media.class": "Audio/Source/Virtual"}),
        source(RAW, "SC450USB Mono", **{"device.id": 50, "api.alsa.card.name": "SC450USB"}),
        source(BUILT_IN, "Built-in Audio Analog Stereo", **{"device.id": 51, "api.alsa.card.name": "HDA Intel PCH"}),
        source("speakers", "Speakers", **{"media.class": "Audio/Sink", "device.id": 51}),
        default_source(default),
    ]


def install(monkeypatch: pytest.MonkeyPatch, folder: Path, objects: list[dict], recording: str = "") -> Path:
    """Put pw-dump and pw-record on the path, and return the file with the arguments of pw-record."""
    programs = folder / "programs"
    programs.mkdir()
    arguments = folder / "arguments.json"
    bodies = {
        "pw-dump": f"print({json.dumps(json.dumps(objects))})",
        "pw-record": f"import json\nopen({str(arguments)!r}, 'w').write(json.dumps(sys.argv[1:]))\n{recording}",
    }
    for name, body in bodies.items():
        program = programs / name
        program.write_text(f"#!{sys.executable}\nimport os, sys, time\n{body}\n")
        program.chmod(0o755)
    monkeypatch.setenv("PATH", str(programs))
    return arguments
