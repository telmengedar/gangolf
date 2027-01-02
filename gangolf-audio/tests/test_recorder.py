import numpy
import pytest

from gangolf_audio.config import Target
from gangolf_audio.display import Display
from gangolf_audio.recorder import Recorder, Recording

RATE = 1000
BLOCK = 10
SELENE = Target("Selene", "F8", "gangolf", "http://selene")
GANGOLF = Target("Gangolf", "F9", "gangolf", "http://gangolf")


class Bench:
    """A recorder fed with a counter as audio, so every sample names its time."""

    def __init__(self) -> None:
        self.recordings: list[Recording] = []
        self.recorder = Recorder(RATE, Display(), self.recordings.append)
        self._time = 0

    def hear(self, milliseconds: int) -> None:
        for _ in range(milliseconds // BLOCK):
            self.recorder.listen(numpy.arange(self._time, self._time + BLOCK, dtype=numpy.float32))
            self._time += BLOCK

    def spans(self) -> list[tuple[str, int, int]]:
        for recording in self.recordings:
            assert numpy.all(numpy.diff(recording.samples) == 1)
        return [(item.target.name, int(item.samples[0]), int(item.samples[-1]) + 1) for item in self.recordings]


def test_press_when_idle_includes_audio_shortly_before_and_after() -> None:
    bench = Bench()
    bench.hear(1000)
    bench.recorder.press(SELENE)
    bench.hear(500)
    bench.recorder.release(SELENE)
    bench.hear(1000)

    assert bench.spans() == [("Selene", 700, 1650)]


def test_press_when_released_a_moment_ago_continues_the_recording() -> None:
    bench = Bench()
    bench.hear(1000)
    bench.recorder.press(SELENE)
    bench.hear(500)
    bench.recorder.release(SELENE)
    bench.hear(140)
    bench.recorder.press(SELENE)
    bench.hear(500)
    assert bench.spans() == []
    bench.recorder.release(SELENE)
    bench.hear(1000)

    assert bench.spans() == [("Selene", 700, 2290)]


def test_press_when_the_recording_has_ended_starts_another_without_shared_audio() -> None:
    bench = Bench()
    bench.hear(1000)
    bench.recorder.press(SELENE)
    bench.hear(500)
    bench.recorder.release(SELENE)
    bench.hear(250)
    bench.recorder.press(GANGOLF)
    bench.hear(100)
    bench.recorder.release(GANGOLF)
    bench.hear(200)

    assert bench.spans() == [("Selene", 700, 1650), ("Gangolf", 1650, 2000)]


def test_press_when_repeated_while_held_gives_one_recording(capsys: pytest.CaptureFixture[str]) -> None:
    bench = Bench()
    bench.hear(300)
    for _ in range(20):
        bench.recorder.press(SELENE)
        bench.hear(30)
        bench.recorder.release(SELENE)
        bench.recorder.press(SELENE)
    bench.recorder.release(SELENE)
    bench.hear(1000)

    assert bench.spans() == [("Selene", 0, 1050)]
    assert capsys.readouterr().out.count("REC → Selene") == 1


def test_press_when_another_target_is_recording_is_ignored_with_one_note(capsys: pytest.CaptureFixture[str]) -> None:
    bench = Bench()
    bench.hear(300)
    bench.recorder.press(SELENE)
    bench.hear(100)
    bench.recorder.press(GANGOLF)
    bench.hear(100)
    bench.recorder.press(GANGOLF)
    bench.recorder.release(GANGOLF)
    bench.hear(300)
    bench.recorder.release(SELENE)
    bench.hear(1000)

    assert bench.spans() == [("Selene", 0, 950)]
    assert capsys.readouterr().out.splitlines() == ["REC → Selene", "F9 ignored, recording for Selene"]


def test_listen_when_the_limit_is_reached_ends_once_until_the_key_is_released(
    capsys: pytest.CaptureFixture[str],
) -> None:
    bench = Bench()
    bench.hear(300)
    bench.recorder.press(SELENE)
    bench.hear(125_000)
    bench.recorder.release(SELENE)
    bench.recorder.press(SELENE)
    bench.hear(1000)
    bench.recorder.release(SELENE)
    bench.hear(1000)
    assert bench.spans() == [("Selene", 0, 120_000)]
    assert capsys.readouterr().out.splitlines() == ["REC → Selene", "Recording ended after 120 s"]

    bench.recorder.press(SELENE)
    bench.hear(100)
    bench.recorder.release(SELENE)
    bench.hear(200)

    assert len(bench.recordings) == 2


def test_finish_when_recording_delivers_what_was_heard() -> None:
    bench = Bench()
    bench.recorder.press(SELENE)
    bench.hear(100)
    bench.recorder.finish()
    bench.recorder.finish()

    assert bench.spans() == [("Selene", 0, 100)]
