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


def run(
    folder: Path,
    texts: list[str | None],
    others: dict[str, list[str | None]] | None = None,
    reference: str = REFERENCE,
) -> str:
    """Compare recordings with these texts, and return the report."""
    for number in range(1, len(texts) + 1):
        write_wav(folder / "recordings" / f"{number:02}.wav", numpy.zeros(number * MODEL_RATE, numpy.float32))
    (folder / "reference.txt").write_text(reference, encoding="utf-8")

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


def test_compare_when_both_readings_are_there_counts_each_model_and_setup(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    chain = ["Der tote Ball rollt", "Ein Vogel sinkt im Garten", RAIN]
    report = run(tmp_path, [*chain, BALL, BIRD, RAIN], {COHERE: [*chain, BALL, None, RAIN]})

    summary = [
        f"Fewest word errors, 0: {QWEN} with raw microphone and {WHISPER} with raw microphone",
        "",
        f"{QWEN}: raw microphone 0 of 15 words wrong (0%), effect chain 3 of 15 words wrong (20%), "
        "usually 3.5 s for a recording, 6.0 s at most",
        f"  on a card for {QWEN}",
        f"{WHISPER}: raw microphone 0 of 15 words wrong (0%), effect chain 3 of 15 words wrong (20%), "
        "usually 3.5 s for a recording, 6.0 s at most",
        f"  on a card for {WHISPER}",
        f"{COHERE}: raw microphone 5 of 15 words wrong (33%), effect chain 3 of 15 words wrong (20%), "
        "usually 3.0 s for a recording, 6.0 s at most",
        f"  on a card for {COHERE}",
    ]
    assert report.splitlines()[:8] == summary
    assert f"01.wav: point 1, effect chain, wrong of 5 words: {QWEN} 2, {WHISPER} 2, {COHERE} 2" in report
    assert f"\n05.wav (point 2, raw microphone)\n{QWEN}: {BIRD}\n{WHISPER}: {BIRD}\n{COHERE}: (no speech)\n" in report
    assert f"point 2: • {BIRD}" in report
    shown = capsys.readouterr().out.splitlines()
    assert shown[-10:] == [*summary, "", f"Comparison, to paste or send: {tmp_path / 'comparison.txt'}"]


def test_compare_when_other_recordings_lie_between_counts_only_the_two_readings(tmp_path: Path) -> None:
    other = "Kann mich jemand hören"
    report = run(tmp_path, [None, BALL, BIRD, other, RAIN, BALL, BIRD, RAIN, other])

    assert places(report) == [
        "01.wav: not counted, fits no point",
        "02.wav: point 1, effect chain",
        "03.wav: point 2, effect chain",
        "04.wav: not counted, fits no point",
        "05.wav: point 3, effect chain",
        "06.wav: point 1, raw microphone",
        "07.wav: point 2, raw microphone",
        "08.wav: point 3, raw microphone",
        "09.wav: not counted, fits no point",
    ]


def test_compare_when_a_point_is_repeated_at_once_counts_only_the_last_try(tmp_path: Path) -> None:
    false_start = "Der rote Ball"
    report = run(tmp_path, [false_start, BALL, BIRD, RAIN, false_start, BALL, BIRD, RAIN])

    assert f"{QWEN}: raw microphone 0 of 15 words wrong (0%), effect chain 0 of 15 words wrong (0%)" in report
    assert places(report)[:6] == [
        "01.wav: point 1, effect chain, not counted, read again later",
        "02.wav: point 1, effect chain",
        "03.wav: point 2, effect chain",
        "04.wav: point 3, effect chain",
        "05.wav: point 1, raw microphone, not counted, read again later",
        "06.wav: point 1, raw microphone",
    ]


@pytest.mark.parametrize(
    "order",
    [
        [1, 2, 3],
        [2, 3, 1, 2, 3],
        [1, 2, 3, 1, 2],
        [1, 2, 3, 1],
        [2, 3, 1, 2, 3, 1],
        [1, 2, 1, 2, 3, 1, 2, 3],
        [1, 2, 3, 1, 2, 3, 1, 2, 3],
        [1, 1, 2, 2, 3, 3],
    ],
)
def test_compare_when_there_are_not_exactly_two_readings_assigns_no_setup(order: list[int], tmp_path: Path) -> None:
    texts = [[BALL, BIRD, RAIN][point - 1] for point in order]
    texts[0] = " ".join(texts[0].split()[:-1])

    report = run(tmp_path, texts, {WHISPER: [texts[0], *texts[1:-1], None]})

    assert report.splitlines()[0] == f"Fewest word errors, 1: {QWEN} and {COHERE}"
    assert "SETUPS NOT TOLD APART: that needs all points read in order, then all of them once more. " in report
    assert f"Found in time order: point {', '.join(map(str, order))}. " in report
    assert f"{QWEN}: setup unclear 1 of {5 * len(order)} words wrong (" in report
    assert places(report) == [f"{number:02}.wav: point {point}, setup unclear" for number, point in enumerate(order, 1)]
    assert "effect chain" not in report
    assert "raw microphone" not in report


@pytest.mark.parametrize(
    ("text", "place"),
    [
        ("Morgen zwei drei vier fünf x y z", "point 2, setup unclear"),
        ("Morgen zwei drei vier x y z q", "point 2, setup unclear"),
        ("Morgen zwei drei x y z q r", "not counted, fits no point"),
        ("Morgen zwei drei vier", "point 2, setup unclear"),
    ],
)
def test_compare_when_points_differ_in_length_measures_the_errors_against_the_length(
    text: str, place: str, tmp_path: Path
) -> None:
    reference = "Morgen regnet es\nMorgen zwei drei vier fünf sechs sieben acht neun zehn"

    assert places(run(tmp_path, [text], reference=reference)) == [f"01.wav: {place}"]


def test_compare_when_one_model_understands_a_recording_matches_it_for_all(tmp_path: Path) -> None:
    report = run(tmp_path, ["Etwas ganz anderes wurde verstanden"], {WHISPER: [BIRD]})

    assert f"01.wav: point 2, setup unclear, wrong of 5 words: {QWEN} 5, {WHISPER} 0, {COHERE} 5" in report


def test_compare_when_nothing_fits_says_so(tmp_path: Path) -> None:
    report = run(tmp_path, ["Kann mich jemand hören"])

    assert report.startswith("No recording fits the reference text\n\nWhich recording")
    assert f"{QWEN}: Kann mich jemand hören\n" in report


def test_compare_when_a_model_cannot_process_a_recording_keeps_it_out_of_its_numbers(tmp_path: Path) -> None:
    texts = ["Der tote Ball rollt langsam", BIRD, RAIN, "Der tote Ball rollt langsam", BIRD, RAIN]
    report = run(tmp_path, texts, {QWEN: [*texts[:3], "broken", BIRD, RAIN]})

    assert report.splitlines()[0] == (
        f"Fewest word errors, 1: {WHISPER} with raw microphone and {WHISPER} with effect chain "
        f"and {COHERE} with raw microphone and {COHERE} with effect chain"
    )
    assert (
        f"{QWEN}: raw microphone 0 of 10 words wrong (0%), effect chain 1 of 15 words wrong (7%), "
        "1 of 6 recordings FAILED and are not in the numbers, usually 3.0 s"
    ) in report
    assert f"04.wav: point 1, raw microphone, wrong of 5 words: {QWEN} FAILED, {WHISPER} 1, {COHERE} 1\n" in report
    assert f"{QWEN}: (failed: out of memory)\n" in report


def test_compare_when_no_model_can_process_a_recording_says_so(tmp_path: Path) -> None:
    report = run(tmp_path, [BALL, "broken"])

    assert f"02.wav: not counted, fits no point, FAILED with {QWEN}, {WHISPER}, {COHERE}\n" in report
    assert f"{QWEN}: setup unclear 0 of 5 words wrong (0%), usually 1.0 s" in report


def test_compare_when_every_model_fails_somewhere_names_no_best_one(tmp_path: Path) -> None:
    others = {QWEN: ["broken", BIRD], WHISPER: [BALL, "broken"], COHERE: ["broken", BIRD]}
    report = run(tmp_path, [BALL, BIRD], others)

    assert report.startswith("No model is named as the best, because none could process all recordings\n")


@pytest.mark.parametrize("error", [ToolError("no luck"), OSError("no luck"), TranscribeError("no luck")])
def test_compare_when_a_model_does_not_load_reports_it_and_runs_the_others(error: Exception, tmp_path: Path) -> None:
    run(tmp_path, [BALL])

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        if model == QWEN:
            raise error
        return ScriptedTranscriber([BALL]), "a card"

    start(tmp_path, load)

    report = (tmp_path / "comparison.txt").read_text(encoding="utf-8")
    assert f"{QWEN}: FAILED, no luck\n" in report
    assert f"01.wav: point 1, setup unclear, wrong of 5 words: {WHISPER} 0, {COHERE} 0\n" in report


def test_compare_when_every_model_fails_writes_no_report(tmp_path: Path) -> None:
    run(tmp_path, [BALL])
    (tmp_path / "comparison.txt").unlink()

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        raise ToolError("download failed")

    with pytest.raises(ToolError, match="no model could be used"):
        start(tmp_path, load)
    assert not (tmp_path / "comparison.txt").exists()


@pytest.mark.parametrize("text", [BALL, "broken"])
def test_compare_when_a_model_is_loaded_has_released_the_one_before(text: str, tmp_path: Path) -> None:
    run(tmp_path, [BALL])
    loaded: list[weakref.ref] = []
    alive: list[int] = []

    def load(model: str) -> tuple[ScriptedTranscriber, str]:
        alive.append(sum(reference() is not None for reference in loaded))
        transcriber = ScriptedTranscriber([text])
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
