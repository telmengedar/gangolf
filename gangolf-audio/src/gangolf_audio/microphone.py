"""The microphone."""

import subprocess
from collections.abc import Callable
from threading import Event, Thread

import numpy

from gangolf_audio.audio import FULL_SCALE, SAMPLE_BYTES
from gangolf_audio.errors import ToolError
from gangolf_audio.sources import SYSTEM_DEFAULT, find_source

RATE = 48_000
BLOCK_SAMPLES = 1024
FIRST_SOUND_SECONDS = 3
FOLLOW_DEFAULT = "-1"


class Microphone:
    """A PipeWire recording that shares the device with other programs and reports mono blocks."""

    def __init__(self, wanted: str, heard: Callable[[numpy.ndarray], None]) -> None:
        source = find_source(wanted)
        self.name = source.label
        self._heard = heard
        if wanted in SYSTEM_DEFAULT:
            target = [f"--target={FOLLOW_DEFAULT}"]
        else:
            target = [f"--target={source.name}", "--properties={ node.dont-reconnect = true }"]
        self._first_sound = Event()
        self._process = subprocess.Popen(
            [
                "pw-record",
                *target,
                f"--rate={RATE}",
                "--channels=1",
                "--format=s16",
                f"--latency={BLOCK_SAMPLES}",
                "--media-role=gangolf-audio",
                "--properties={ application.name = gangolf-audio }",
                "-",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
        )
        Thread(target=self._read, daemon=True).start()
        if not self._first_sound.wait(FIRST_SOUND_SECONDS):
            self.close()
            raise ToolError(
                f"{source.description} gives no sound. Another program may hold it alone: "
                "choose its PulseAudio or PipeWire input there instead of ALSA"
            )

    def close(self) -> None:
        """End the recording."""
        self._process.kill()
        self._process.wait()

    def _read(self) -> None:
        size = BLOCK_SAMPLES * SAMPLE_BYTES
        while len(block := self._process.stdout.read(size)) == size:
            self._heard(numpy.frombuffer(block, "<i2").astype(numpy.float32) / FULL_SCALE)
            self._first_sound.set()
        self._process.stdout.close()
