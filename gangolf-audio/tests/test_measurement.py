from pathlib import Path

import pytest

from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.measurement import measure

FAKE_ENGINE = Path(__file__).with_name("fake_engine")
NAMES = ["Selene", "OBS"]


def run(monkeypatch: pytest.MonkeyPatch, report: Path, names: list[str]) -> None:
    monkeypatch.setenv("__GL_SHADER_DISK_CACHE_PATH", "")
    monkeypatch.syspath_prepend(FAKE_ENGINE)
    measure(Path("check"), Path("speech.gguf"), names, "auto", report, Display(), pause_seconds=0)


def test_measure_when_a_gpu_exists_writes_the_times_of_three_starts(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capfd: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("TEST_GPU", "1")
    report = tmp_path / "measurement.txt"

    run(monkeypatch, report, NAMES)

    prepared = [f"Prepared {done} of 7" for done in range(1, 8)]
    pause = "Pause of 0 s, then one more time is measured"
    assert capfd.readouterr().out.splitlines() == [
        "Measuring: without preparation, empty shader cache",
        pause,
        "Measuring: start of the tool, empty shader cache",
        *prepared,
        pause,
        "Measuring: start of the tool, filled shader cache",
        *prepared,
        pause,
    ]
    head, *starts = report.read_text().split("\n\n")
    assert "speech.gguf, 2 names, language auto" in head
    assert [start.splitlines()[0] for start in starts] == [
        "without preparation, empty shader cache",
        "start of the tool, empty shader cache",
        "start of the tool, filled shader cache",
    ]
    for start in starts:
        assert "Test GPU" in start
        assert "\nready after " in start
        assert start.count(" s of audio: first ") == 10
        assert "\nafter a pause of 0 s: " in start
        assert "ENDED EARLY" not in start
    caches = [start.splitlines()[-1] for start in starts]
    assert caches == ["shader cache: 2.0 MB", "shader cache: 2.0 MB", "shader cache: 4.0 MB"]


@pytest.mark.parametrize(
    ("end", "names", "measured"), [("killed", NAMES, 1), ("failed", NAMES, 1), ("failed", [], 6)]
)
def test_measure_when_the_last_start_dies_ends_and_keeps_all_times(
    end: str,
    names: list[str],
    measured: int,
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setenv("TEST_GPU", "1")
    monkeypatch.setenv("TEST_END", end)
    report = tmp_path / "measurement.txt"

    run(monkeypatch, report, names)

    _, *starts = report.read_text().split("\n\n")
    assert [start.count(" s of audio: first ") for start in starts] == [10, 10, measured]
    assert ["ENDED EARLY: " in start for start in starts] == [False, False, True]
    assert "ENDED EARLY: start of the tool, filled shader cache" in capsys.readouterr().out


def test_measure_when_the_engine_returns_text_keeps_text_and_names_out_of_the_file(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    monkeypatch.setenv("TEST_GPU", "1")
    report = tmp_path / "measurement.txt"

    run(monkeypatch, report, NAMES)

    written = report.read_text()
    assert "s of audio" in written
    assert not any(word in written for word in ("SPOKEN", "Selene", "OBS"))


def test_measure_when_there_is_no_separate_gpu_says_so(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.delenv("TEST_GPU", raising=False)

    with pytest.raises(ToolError, match="no separate GPU"):
        run(monkeypatch, tmp_path / "measurement.txt", NAMES)
