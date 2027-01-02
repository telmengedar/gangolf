import json
import time
from pathlib import Path
from queue import SimpleQueue

import numpy
import pytest

from gangolf_audio.errors import ToolError
from gangolf_audio.microphone import BLOCK_SAMPLES, Microphone
from pipewire import EFFECT, RAW, install, laptop

PLAY = f"""
import array
os.write(1, array.array("h", [8192] * {BLOCK_SAMPLES} + [-16384] * {BLOCK_SAMPLES}).tobytes() + b"error text")
"""


def test_microphone_when_opened_reports_blocks_of_the_chosen_source(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    arguments = install(monkeypatch, tmp_path, laptop(EFFECT), PLAY)
    blocks: SimpleQueue = SimpleQueue()

    microphone = Microphone("SC450USB: USB Audio (hw:2,0)", blocks.put)
    heard: list[numpy.ndarray] = [blocks.get(timeout=5), blocks.get(timeout=5)]
    microphone.close()

    assert microphone.name == "SC450USB Mono"
    assert [(block.dtype, block.tolist()) for block in heard] == [
        (numpy.float32, [0.25] * BLOCK_SAMPLES),
        (numpy.float32, [-0.5] * BLOCK_SAMPLES),
    ]
    assert blocks.empty()
    given = json.loads(arguments.read_text())
    assert f"--target={RAW}" in given
    assert any("node.dont-reconnect = true" in argument for argument in given)


@pytest.mark.parametrize("wanted", ["", "pipewire", "default"])
def test_microphone_when_the_system_default_is_wanted_asks_for_it_by_target(
    wanted: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    arguments = install(monkeypatch, tmp_path, laptop(EFFECT), PLAY)

    microphone = Microphone(wanted, lambda block: None)
    microphone.close()

    assert microphone.name == "SC450USB Voice Effects (effect or virtual, no microphone)"
    given = json.loads(arguments.read_text())
    assert [argument for argument in given if argument.startswith("--target")] == ["--target=-1"]
    assert not any("dont-reconnect" in argument for argument in given)


@pytest.mark.parametrize("recording", ["time.sleep(60)", "print('error text')"])
def test_microphone_when_it_gives_no_sound_says_so_and_ends_the_recording(
    recording: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    started = tmp_path / "process"
    install(
        monkeypatch, tmp_path, laptop(EFFECT), f"open({str(started)!r}, 'w').write(str(os.getpid()))\n{recording}"
    )

    with pytest.raises(ToolError, match="SC450USB Mono gives no sound. Another program may hold it"):
        Microphone("SC450USB", lambda block: None)

    assert not Path("/proc", started.read_text()).exists()


def test_close_when_recording_ends_the_program(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    started = tmp_path / "process"
    install(
        monkeypatch,
        tmp_path,
        laptop(EFFECT),
        f"open({str(started)!r}, 'w').write(str(os.getpid()))\nwhile True: os.write(1, bytes(2048)); time.sleep(0.01)",
    )
    blocks: list[numpy.ndarray] = []
    microphone = Microphone("SC450USB", blocks.append)
    process = Path("/proc", started.read_text())
    assert process.exists()

    microphone.close()

    assert not process.exists()
    time.sleep(0.2)
    count = len(blocks)
    time.sleep(0.2)
    assert len(blocks) == count
