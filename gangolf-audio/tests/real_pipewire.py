"""A PipeWire of its own for one test, apart from the one of the desktop."""

import array
import json
import os
import shutil
import subprocess
import time
from collections.abc import Callable
from pathlib import Path

import pytest

SERVERS = ("dbus-daemon", "pipewire", "wireplumber")
RATE = 48_000
LOUD = 500
WAIT_SECONDS = 60


class RealPipeWire:
    """PipeWire and its session manager in a folder, with that folder as the home of the user."""

    def __init__(self, folder: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        programs = (*SERVERS, "pw-cli", "pw-dump", "pw-play", "pw-record")
        missing = [program for program in programs if not shutil.which(program)]
        if missing:
            pytest.skip(f"no PipeWire here: {', '.join(missing)} missing")
        self.home = folder / "home"
        runtime = folder / "run"
        runtime.mkdir(mode=0o700)
        defaults = Path(os.environ.get("PIPEWIRE_CONFIG_DIR", "/usr/share/pipewire"))
        shutil.copytree(defaults, self.home / ".config" / "pipewire")
        for name in ("PIPEWIRE_CONFIG_DIR", "PIPEWIRE_REMOTE", "XDG_CONFIG_HOME", "PULSE_SERVER"):
            monkeypatch.delenv(name, raising=False)
        monkeypatch.setenv("HOME", str(self.home))
        monkeypatch.setenv("XDG_RUNTIME_DIR", str(runtime))
        monkeypatch.setenv("XDG_STATE_HOME", str(folder / "state"))
        monkeypatch.setenv("DBUS_SESSION_BUS_ADDRESS", f"unix:path={runtime / 'bus'}")
        self._runtime = runtime
        self._servers: list[subprocess.Popen] = []

    def start(self) -> None:
        """Start the servers, as a login does."""
        session = Path(os.environ.get("DBUS_SESSION_CONFIG", "/usr/share/dbus-1/session.conf"))
        bus = os.environ["DBUS_SESSION_BUS_ADDRESS"]
        self._start(["dbus-daemon", f"--config-file={session}", f"--address={bus}", "--nofork"])
        wait_for(lambda: (self._runtime / "bus").exists())
        self._start(["pipewire"])
        wait_for(lambda: (self._runtime / "pipewire-0").exists())
        self._start(["wireplumber"])
        wait_for(lambda: any(item.get("metadata") is not None for item in self.objects()))

    def stop(self) -> None:
        """End the servers."""
        for server in reversed(self._servers):
            server.kill()
            server.wait()
        self._servers.clear()
        for socket in self._runtime.glob("*"):
            if not socket.is_dir():
                socket.unlink()

    def add_device(self, name: str) -> None:
        """Add an output that counts as a sound device, and wait until it is there."""
        properties = {
            "factory.name": "support.null-audio-sink",
            "node.name": name,
            "node.description": name.title(),
            "media.class": "Audio/Sink",
            "audio.position": ["FL", "FR"],
            "priority.session": 1000,
            "object.linger": True,
        }
        subprocess.run(["pw-cli", "create-node", "adapter", json.dumps(properties)], check=True, capture_output=True)
        wait_for(lambda: name in self.outputs())

    def add_microphone(self, name: str) -> None:
        """Add a source that is silent, and wait until it is there."""
        properties = {
            "factory.name": "support.null-audio-sink",
            "node.name": name,
            "node.description": name.title(),
            "media.class": "Audio/Source/Virtual",
            "audio.position": ["FL", "FR"],
            "object.linger": True,
        }
        subprocess.run(["pw-cli", "create-node", "adapter", json.dumps(properties)], check=True, capture_output=True)
        wait_for(lambda: any(name == shown.get("node.name") for shown in self._properties()))

    def remove(self, name: str) -> None:
        """Take an output away, as unplugging does."""
        subprocess.run(["pw-cli", "destroy", name], check=True, capture_output=True)
        wait_for(lambda: name not in self.outputs())

    def objects(self) -> list[dict]:
        """Return what pw-dump shows."""
        answer = subprocess.run(["pw-dump"], capture_output=True, timeout=WAIT_SECONDS)
        if answer.returncode != 0 or not answer.stdout:
            return []
        return json.JSONDecoder().raw_decode(answer.stdout.decode())[0]

    def outputs(self) -> list[str]:
        """Return the names of all outputs."""
        return sorted(shown["node.name"] for shown in self._properties() if shown.get("media.class") == "Audio/Sink")

    def default_output(self) -> str:
        """Return the name of the output the system plays on by itself."""
        for item in self.objects():
            for entry in item.get("metadata", []):
                if entry["key"] == "default.audio.sink":
                    return entry["value"]["name"]
        return ""

    def record(self, output: str, path: Path) -> subprocess.Popen:
        """Record what is played on an output."""
        recorder = subprocess.Popen(
            [
                "pw-record",
                f"--target={output}",
                "--properties={ stream.capture.sink = true, node.dont-reconnect = true }",
                f"--rate={RATE}",
                "--channels=1",
                "--format=s16",
                "-",
            ],
            stdout=path.open("wb"),
        )
        self._servers.append(recorder)
        wait_for(lambda: path.exists() and path.stat().st_size > RATE)
        return recorder

    def _properties(self) -> list[dict]:
        return [(item.get("info") or {}).get("props") or {} for item in self.objects()]

    def _start(self, command: list[str]) -> None:
        self._servers.append(subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))


def loud_samples(recording: Path) -> int:
    """Count the samples of a recording that are no silence."""
    samples = array.array("h")
    data = recording.read_bytes()
    samples.frombytes(data[: len(data) // 2 * 2])
    return sum(abs(sample) > LOUD for sample in samples)


def wait_for(done: Callable[[], bool]) -> None:
    """Wait until something has happened."""
    end = time.monotonic() + WAIT_SECONDS
    while not done():
        assert time.monotonic() < end, "waited too long"
        time.sleep(0.1)
