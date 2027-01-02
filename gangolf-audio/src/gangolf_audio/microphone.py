"""The microphone."""

from collections.abc import Callable
from types import ModuleType

import numpy

from gangolf_audio.errors import ToolError


class Microphone:
    """An open input stream that reports mono blocks at the real rate of the device."""

    def __init__(self, wanted: str, heard: Callable[[numpy.ndarray], None]) -> None:
        sounddevice = load_sounddevice()
        try:
            if sounddevice._initialized:
                sounddevice._terminate()
            sounddevice._initialize()
            device = self._find(sounddevice, wanted)
            self._stream = self._open(sounddevice, device, heard)
        except sounddevice.PortAudioError as error:
            raise ToolError(f"the microphone does not open: {error}") from error
        self.name = device["name"]
        self.rate = round(self._stream.samplerate)

    def close(self) -> None:
        """Close the stream."""
        self._stream.close()

    @staticmethod
    def _find(sounddevice: ModuleType, wanted: str) -> dict:
        if not wanted:
            return sounddevice.query_devices(kind="input")
        inputs = [device for device in sounddevice.query_devices() if device["max_input_channels"] > 0]
        for device in inputs:
            if wanted.casefold() in device["name"].casefold():
                return device
        names = ", ".join(device["name"] for device in inputs)
        raise ToolError(f"no microphone has {wanted!r} in its name, there are: {names}")

    @staticmethod
    def _open(sounddevice: ModuleType, device: dict, heard: Callable[[numpy.ndarray], None]):
        def take(block: numpy.ndarray, *_: object) -> None:
            heard(block[:, 0].copy())

        def start(channels: int):
            stream = sounddevice.InputStream(
                device=device["index"],
                channels=channels,
                samplerate=device["default_samplerate"],
                dtype="float32",
                callback=take,
            )
            stream.start()
            return stream

        try:
            return start(1)
        except sounddevice.PortAudioError:
            return start(device["max_input_channels"])


def load_sounddevice() -> ModuleType:
    """Import sounddevice, which needs the PortAudio library of the system."""
    try:
        import sounddevice
    except OSError as error:
        raise ToolError("PortAudio is missing, install it with: sudo apt install libportaudio2") from error
    return sounddevice
