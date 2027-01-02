import sys
from types import SimpleNamespace

import numpy
import pytest

from gangolf_audio.errors import ToolError
from gangolf_audio.microphone import Microphone

DEVICES = [
    {"index": 0, "name": "Speakers", "max_input_channels": 0, "default_samplerate": 48_000.0},
    {"index": 1, "name": "Built-in", "max_input_channels": 2, "default_samplerate": 48_000.0},
    {"index": 2, "name": "Shure MV7: USB Audio", "max_input_channels": 2, "default_samplerate": 44_100.0},
]


class PortAudioError(Exception):
    """The error of sounddevice."""


class StereoOnlyStream:
    """A stream that refuses mono and reuses its buffer, as drivers do."""

    def __init__(self, device: int, channels: int, samplerate: float, dtype: str, callback) -> None:
        if channels == 1:
            raise PortAudioError("Invalid number of channels")
        self.samplerate = samplerate
        self._callback = callback
        self._buffer = numpy.zeros((4, channels), dtype)

    def start(self) -> None:
        for value in (0.25, 0.5):
            self._buffer[:] = [value, -value]
            self._callback(self._buffer, 4, None, None)

    def close(self) -> None:
        pass


class BrokenStream:
    """A stream that never opens."""

    def __init__(self, **_: object) -> None:
        raise PortAudioError("Device unavailable")


def install(monkeypatch: pytest.MonkeyPatch, stream: type) -> None:
    def query_devices(kind: str | None = None):
        return DEVICES[1] if kind == "input" else DEVICES

    module = SimpleNamespace(
        InputStream=stream,
        PortAudioError=PortAudioError,
        query_devices=query_devices,
        _initialized=1,
        _initialize=lambda: None,
        _terminate=lambda: None,
    )
    monkeypatch.setitem(sys.modules, "sounddevice", module)


def test_microphone_when_part_of_the_name_is_given_opens_that_device(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, StereoOnlyStream)
    blocks: list[numpy.ndarray] = []

    microphone = Microphone("shure", blocks.append)

    assert (microphone.name, microphone.rate) == ("Shure MV7: USB Audio", 44_100)
    assert [block.tolist() for block in blocks] == [[0.25] * 4, [0.5] * 4]


def test_microphone_when_no_name_is_given_opens_the_system_default(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, StereoOnlyStream)

    assert Microphone("", lambda block: None).name == "Built-in"


def test_microphone_when_the_name_matches_nothing_lists_the_inputs(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, StereoOnlyStream)

    with pytest.raises(ToolError, match="there are: Built-in, Shure MV7: USB Audio"):
        Microphone("Rode", lambda block: None)


def test_microphone_when_the_device_does_not_open_says_so(monkeypatch: pytest.MonkeyPatch) -> None:
    install(monkeypatch, BrokenStream)

    with pytest.raises(ToolError, match="the microphone does not open: Device unavailable"):
        Microphone("", lambda block: None)


def test_microphone_when_portaudio_is_missing_names_the_package(
    monkeypatch: pytest.MonkeyPatch, tmp_path_factory: pytest.TempPathFactory
) -> None:
    folder = tmp_path_factory.mktemp("modules")
    (folder / "sounddevice.py").write_text('raise OSError("PortAudio library not found")\n')
    monkeypatch.delitem(sys.modules, "sounddevice", raising=False)
    monkeypatch.syspath_prepend(folder)

    with pytest.raises(ToolError, match="libportaudio2"):
        Microphone("", lambda block: None)
