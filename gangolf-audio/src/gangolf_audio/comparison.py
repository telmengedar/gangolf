"""Comparison of all models over recordings of a known text."""

from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path

from transcribe_cpp import TranscribeError

from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.folder import find_recordings, transcribe_recording
from gangolf_audio.matching import SETUPS, Match, match_recordings
from gangolf_audio.models import MODELS
from gangolf_audio.transcriber import Transcriber, Transcription
from gangolf_audio.words import count_errors, to_words


@dataclass(frozen=True)
class ModelRun:
    """What one model understood in each recording, and where it ran."""

    model: str
    device: str
    results: dict[str, tuple[Transcription | None, str]]

    def words(self, recording: str) -> list[str]:
        """Return the words understood in a recording."""
        transcription, _ = self.results[recording]
        return to_words(transcription.text) if transcription else []


def compare(
    reference: Path,
    folder: Path,
    report: Path,
    load: Callable[[str], tuple[Transcriber, str]],
    display: Display,
) -> None:
    """Run every model over the recordings, count its word errors against the reference and write the report."""
    texts = _read_points(reference)
    points = [to_words(text) for text in texts]
    recordings = find_recordings(folder)

    runs = []
    failures = []
    for model in MODELS:
        try:
            runs.append(_run(model, recordings, load, display))
        except (ToolError, OSError, TranscribeError) as error:
            display.failed(model, error)
            failures.append(f"{model}: FAILED, {error}")
    if not runs:
        raise ToolError("no model could be used")

    matches = match_recordings(points, {path.name: [run.words(path.name) for run in runs] for path in recordings})
    summary = [*_summary(points, runs, matches), *failures]
    lines = [*summary, "", *_matches(points, runs, matches), "", *_texts(texts, runs, matches)]
    report.write_text("\n".join(lines) + "\n", encoding="utf-8")
    display.comparison(summary, report)


def _read_points(reference: Path) -> list[str]:
    lines = reference.read_text(encoding="utf-8").splitlines() if reference.exists() else []
    points = [line.strip() for line in lines if to_words(line)]
    if not points:
        raise ToolError(f"write the text that was read into {reference}, one line for each recording")
    return points


def _run(
    model: str, recordings: list[Path], load: Callable[[str], tuple[Transcriber, str]], display: Display
) -> ModelRun:
    transcriber, device = load(model)
    return ModelRun(model, device, {path.name: transcribe_recording(path, transcriber, display) for path in recordings})


def _summary(points: list[list[str]], runs: list[ModelRun], matches: list[Match]) -> list[str]:
    scores = []
    lines = []
    for run in runs:
        parts = []
        for setup in reversed(SETUPS):
            counted = [match for match in matches if match.counted and match.setup == setup]
            if not counted:
                parts.append(f"{setup} no recording found")
                continue
            errors = sum(_errors(points, run, match) for match in counted)
            words = sum(len(points[match.point]) for match in counted)
            scores.append((errors / words, f"{run.model} with {setup}"))
            parts.append(f"{setup} {errors} of {words} words wrong ({errors / words:.0%})")
        lines += [f"{run.model}: {', '.join([*parts, *_seconds(run, matches)])}", f"  on {run.device}"]
    return [_best(scores), *_missing(len(points), matches), "", *lines]


def _best(scores: list[tuple[float, str]]) -> str:
    if not scores:
        return "No recording fits the reference text"
    fewest = min(share for share, _ in scores)
    names = " and ".join(name for share, name in scores if share == fewest)
    return f"Fewest word errors ({fewest:.0%}): {names}"


def _missing(points: int, matches: list[Match]) -> list[str]:
    lines = []
    for setup in SETUPS:
        found = {match.point for match in matches if match.setup == setup}
        missing = [str(point + 1) for point in range(points) if point not in found]
        if missing:
            lines.append(f"MISSING for {setup}: point {', '.join(missing)}")
    return lines


def _seconds(run: ModelRun, matches: list[Match]) -> list[str]:
    results = [run.results[match.recording][0] for match in matches if match.counted]
    seconds = [transcription.seconds for transcription in results if transcription]
    if not seconds:
        return []
    return [f"{sum(seconds) / len(seconds):.1f} s for a recording on average, {max(seconds):.1f} s at most"]


def _errors(points: list[list[str]], run: ModelRun, match: Match) -> int:
    return count_errors(points[match.point], run.words(match.recording))


def _matches(points: list[list[str]], runs: list[ModelRun], matches: list[Match]) -> list[str]:
    lines = ["Which recording was taken for what, in time order. Please check:"]
    for match in matches:
        place = _place(match)
        if match.counted:
            errors = ", ".join(f"{run.model} {_errors(points, run, match)}" for run in runs)
            place += f", wrong of {len(points[match.point])} words: {errors}"
        lines.append(f"{match.recording}: {place}")
    return lines


def _place(match: Match) -> str:
    if match.point is None:
        return "not counted, fits no point"
    place = f"point {match.point + 1}, {match.setup}"
    return place if match.counted else f"{place}, not counted, read again later"


def _texts(texts: list[str], runs: list[ModelRun], matches: list[Match]) -> list[str]:
    lines = ["Reference:", *(f"point {number}: {text}" for number, text in enumerate(texts, 1))]
    for match in matches:
        lines += ["", f"{match.recording} ({_place(match)})"]
        lines += [f"{run.model}: {run.results[match.recording][1]}" for run in runs]
    return lines
