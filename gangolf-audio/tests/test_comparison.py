import weakref
from collections.abc import Callable
from pathlib import Path

import numpy
import pytest
from transcribe_cpp import TranscribeError

from gangolf_audio.audio import MODEL_RATE, write_wav
from gangolf_audio.comparison import compare
from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.transcriber import Transcription

QWEN = "qwen3-asr-1.7b"
WHISPER = "whisper-large-v3-turbo"
COHERE = "cohere-transcribe-2.0"
REFERENCE = "• Der rote Ball rollt langsam.\n\n• Ein Vogel singt im Garten.\n• Morgen regnet es überall wieder.\n"
BALL = "Der rote Ball rollt langsam."
BIRD = "Ein Vogel singt im Garten."
RAIN = "Morgen regnet es überall wieder."


class ScriptedTranscriber:
    """A transcriber that answers a recording of n seconds with text n - 1."""

    def __init__(self, texts: list[str | None]) -> None:
        self._texts = texts

    def transcribe(self, samples: numpy.ndarray) -> Transcription | None:
        number = len(samples) // MODEL_RATE
        text = self._texts[number - 1]
        if text == "broken":
            raise TranscribeError("out of memory")
        return Transcription(text, "de", float(number)) if text else None


def run(folder: Path, texts: list[str | None], others: dict[str, list[str | None]] | None = None) -> str:
    """Compare recordings with these texts, and return the report."""
    for number in range(1, len(texts) + 1):
        write_wav(folder / "recordings" / f"{number:02}.wav", numpy.zeros(number * MODEL_RATE, numpy.float32))
    (folder / "reference.txt").write_text(REFERENCE, encoding="utf-8")

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        return ScriptedTranscriber((others or {}).get(model, texts)), f"a card for {model}"

    start(folder, load)
    return (folder / "comparison.txt").read_text(encoding="utf-8")


def start(folder: Path, load: Callable[[str], tuple[ScriptedTranscriber, str]]) -> None:
    compare(folder / "reference.txt", folder / "recordings", folder / "comparison.txt", load, Display())


def places(report: str) -> list[str]:
    """Return what each recording was taken for."""
    lines = report.split("Please check:\n")[1].split("\n\n")[0].splitlines()
    return [line.split(", wrong of")[0] for line in lines]


def test_compare_when_both_passes_are_there_counts_each_model_and_setup(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    chain = ["Der tote Ball rollt", "Ein Vogel sinkt im Garten", RAIN]
    report = run(tmp_path, [*chain, BALL, BIRD, RAIN], {COHERE: [*chain, BALL, None, "broken"]})

    summary = [
        f"Fewest word errors (0%): {QWEN} with raw microphone and {WHISPER} with raw microphone",
        "",
        f"{QWEN}: raw microphone 0 of 15 words wrong (0%), effect chain 3 of 15 words wrong (20%), "
        "3.5 s for a recording on average, 6.0 s at most",
        f"  on a card for {QWEN}",
        f"{WHISPER}: raw microphone 0 of 15 words wrong (0%), effect chain 3 of 15 words wrong (20%), "
        "3.5 s for a recording on average, 6.0 s at most",
        f"  on a card for {WHISPER}",
        f"{COHERE}: raw microphone 10 of 15 words wrong (67%), effect chain 3 of 15 words wrong (20%), "
        "2.5 s for a recording on average, 4.0 s at most",
        f"  on a card for {COHERE}",
    ]
    assert report.splitlines()[:8] == summary
    assert f"01.wav: point 1, effect chain, wrong of 5 words: {QWEN} 2, {WHISPER} 2, {COHERE} 2" in report
    assert f"\n05.wav (point 2, raw microphone)\n{QWEN}: {BIRD}\n{WHISPER}: {BIRD}\n{COHERE}: (no speech)\n" in report
    assert f"{COHERE}: (failed: out of memory)" in report
    assert f"point 2: • {BIRD}" in report
    assert "MISSING" not in report
    shown = capsys.readouterr().out.splitlines()
    assert shown[-10:] == [*summary, "", f"Comparison, to paste or send: {tmp_path / 'comparison.txt'}"]


@pytest.mark.parametrize(
    ("texts", "expected"),
    [
        (
            [None, "Hallo", BALL, BIRD, "Kann mich jemand hören", RAIN, BALL, BIRD, RAIN, "Mach bitte das Fenster zu"],
            [
                "01.wav: not counted, fits no point",
                "02.wav: not counted, fits no point",
                "03.wav: point 1, effect chain",
                "04.wav: point 2, effect chain",
                "05.wav: not counted, fits no point",
                "06.wav: point 3, effect chain",
                "07.wav: point 1, raw microphone",
                "08.wav: point 2, raw microphone",
                "09.wav: point 3, raw microphone",
                "10.wav: not counted, fits no point",
            ],
        ),
        (
            [BALL, BALL, BIRD, RAIN, BALL, BIRD, RAIN],
            [
                "01.wav: point 1, effect chain, not counted, read again later",
                "02.wav: point 1, effect chain",
                "03.wav: point 2, effect chain",
                "04.wav: point 3, effect chain",
                "05.wav: point 1, raw microphone",
                "06.wav: point 2, raw microphone",
                "07.wav: point 3, raw microphone",
            ],
        ),
        (
            [BALL, BIRD, RAIN, BALL, BIRD],
            [
                "01.wav: point 1, effect chain",
                "02.wav: point 2, effect chain",
                "03.wav: point 3, effect chain",
                "04.wav: point 1, raw microphone",
                "05.wav: point 2, raw microphone",
            ],
        ),
    ],
)
def test_compare_when_the_folder_holds_more_or_less_shows_what_each_recording_is(
    texts: list[str | None], expected: list[str], tmp_path: Path
) -> None:
    assert places(run(tmp_path, texts)) == expected


def test_compare_when_a_point_is_missing_names_it_before_the_numbers(tmp_path: Path) -> None:
    report = run(tmp_path, [BALL, BIRD, RAIN, BALL])

    assert report.splitlines()[1:3] == ["MISSING for raw microphone: point 2, 3", ""]


def test_compare_when_one_model_understands_a_recording_matches_it_for_all(tmp_path: Path) -> None:
    report = run(tmp_path, ["Etwas ganz anderes wurde verstanden"], {WHISPER: [BIRD]})

    assert f"01.wav: point 2, effect chain, wrong of 5 words: {QWEN} 5, {WHISPER} 0, {COHERE} 5" in report
    assert f"{QWEN}: raw microphone no recording found, effect chain 5 of 5" in report


def test_compare_when_nothing_fits_says_so(tmp_path: Path) -> None:
    report = run(tmp_path, ["Kann mich jemand hören"])

    assert report.startswith(
        "No recording fits the reference text\n"
        "MISSING for effect chain: point 1, 2, 3\n"
        "MISSING for raw microphone: point 1, 2, 3\n\n"
    )
    assert f"{QWEN}: raw microphone no recording found, effect chain no recording found\n" in report


def test_compare_when_a_model_fails_reports_it_and_runs_the_others(tmp_path: Path) -> None:
    run(tmp_path, [BALL])

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        if model == QWEN:
            raise ToolError("download failed")
        return ScriptedTranscriber([BALL]), "a card"

    start(tmp_path, load)

    report = (tmp_path / "comparison.txt").read_text(encoding="utf-8")
    assert f"{QWEN}: FAILED, download failed\n" in report
    assert f"01.wav: point 1, effect chain, wrong of 5 words: {WHISPER} 0, {COHERE} 0\n" in report


def test_compare_when_every_model_fails_writes_no_report(tmp_path: Path) -> None:
    run(tmp_path, [BALL])
    (tmp_path / "comparison.txt").unlink()

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        raise ToolError("download failed")

    with pytest.raises(ToolError, match="no model could be used"):
        start(tmp_path, load)
    assert not (tmp_path / "comparison.txt").exists()


def test_compare_when_a_model_is_loaded_has_released_the_one_before(tmp_path: Path) -> None:
    run(tmp_path, [BALL])
    loaded: list[weakref.ref] = []
    alive: list[int] = []

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        alive.append(sum(reference() is not None for reference in loaded))
        transcriber = ScriptedTranscriber([BALL])
        loaded.append(weakref.ref(transcriber))
        return transcriber, "a card"

    start(tmp_path, load)

    assert alive == [0, 0, 0]


@pytest.mark.parametrize("text", [None, "\n • \n"])
def test_compare_when_there_is_no_reference_text_names_the_file(text: str | None, tmp_path: Path) -> None:
    if text is not None:
        (tmp_path / "reference.txt").write_text(text, encoding="utf-8")

    with pytest.raises(ToolError, match=f"write the text that was read into {tmp_path}/reference.txt"):
        start(tmp_path, lambda model: pytest.fail("a model was loaded"))
