from pathlib import Path

import pytest

from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.measurement import measure

FAKE_ENGINE = Path(__file__).with_name("fake_engine")


def run(monkeypatch: pytest.MonkeyPatch, report: Path) -> None:
    monkeypatch.setenv("__GL_SHADER_DISK_CACHE_PATH", "")
    monkeypatch.syspath_prepend(FAKE_ENGINE)
    measure(Path("check"), Path("speech.gguf"), ["Selene", "OBS"], "auto", report, Display(), pause_seconds=0)


def test_measure_when_a_gpu_exists_writes_the_times_of_three_starts(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    monkeypatch.setenv("TEST_GPU", "1")
    report = tmp_path / "measurement.txt"

    run(monkeypatch, report)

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


@pytest.mark.parametrize("end", ["killed", "failed"])
def test_measure_when_the_last_start_dies_ends_and_keeps_all_times(
    end: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("TEST_GPU", "1")
    monkeypatch.setenv("TEST_END", end)
    report = tmp_path / "measurement.txt"

    run(monkeypatch, report)

    _, *starts = report.read_text().split("\n\n")
    assert [start.count(" s of audio: first ") for start in starts] == [10, 10, 1]
    assert ["ENDED EARLY: " in start for start in starts] == [False, False, True]
    assert "ENDED EARLY: start of the tool, filled shader cache" in capsys.readouterr().out


def test_measure_when_the_engine_returns_text_keeps_text_and_names_out_of_the_file(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    monkeypatch.setenv("TEST_GPU", "1")
    report = tmp_path / "measurement.txt"

    run(monkeypatch, report)

    written = report.read_text()
    assert "s of audio" in written
    assert not any(word in written for word in ("SPOKEN", "Selene", "OBS"))


def test_measure_when_there_is_no_separate_gpu_says_so(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.delenv("TEST_GPU", raising=False)

    with pytest.raises(ToolError, match="no separate GPU"):
        run(monkeypatch, tmp_path / "measurement.txt")
