"""Comparison of all models over recordings of a known text."""

from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path
from statistics import median

from transcribe_cpp import TranscribeError

from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.folder import describe, find_recordings, transcribe_recording
from gangolf_audio.matching import SETUPS, UNCLEAR, Match, match_recordings
from gangolf_audio.models import MODELS
from gangolf_audio.transcriber import Transcriber, Transcription
from gangolf_audio.words import count_errors, to_words


@dataclass(frozen=True)
class ModelRun:
    """What one model understood in each recording, and where it ran."""

    model: str
    device: str
    outcomes: dict[str, Transcription | ToolError | None]

    def processed(self, recording: str) -> bool:
        """Whether the model could process a recording."""
        return not isinstance(self.outcomes[recording], ToolError)

    def words(self, recording: str) -> list[str]:
        """Return the words understood in a processed recording."""
        transcription = self.outcomes[recording]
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

    heard = {path.name: [run.words(path.name) for run in runs if run.processed(path.name)] for path in recordings}
    matches = match_recordings(points, heard)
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
    counted = [match for match in matches if match.counted]
    if not counted:
        return ["No recording fits the reference text"]
    scores = []
    lines = []
    for run in runs:
        processed = [match for match in counted if run.processed(match.recording)]
        parts = []
        for setup in (*reversed(SETUPS), UNCLEAR):
            chosen = [match for match in processed if match.setup == setup]
            if chosen:
                errors = sum(_errors(points, run, match) for match in chosen)
                words = sum(len(points[match.point]) for match in chosen)
                parts.append(f"{setup} {errors} of {words} words wrong ({errors / words:.0%})")
                if processed == counted:
                    scores.append((errors, run.model if setup == UNCLEAR else f"{run.model} with {setup}"))
        if processed != counted:
            failed = len(counted) - len(processed)
            parts.append(f"{failed} of {len(counted)} recordings FAILED and are not in the numbers")
        lines += [f"{run.model}: {', '.join([*parts, *_seconds(run, processed)])}", f"  on {run.device}"]
    return [_best(scores), *_doubt(matches), "", *lines]


def _best(scores: list[tuple[int, str]]) -> str:
    if not scores:
        return "No model is named as the best, because none could process all recordings"
    fewest = min(errors for errors, _ in scores)
    return f"Fewest word errors, {fewest}: {' and '.join(name for errors, name in scores if errors == fewest)}"


def _doubt(matches: list[Match]) -> list[str]:
    order = [str(match.point + 1) for match in matches if match.setup == UNCLEAR]
    if not order:
        return []
    return [
        "SETUPS NOT TOLD APART: that needs all points read in order, then all of them once more. "
        f"Found in time order: point {', '.join(order)}. Move recordings that do not belong here out of the folder"
    ]


def _seconds(run: ModelRun, matches: list[Match]) -> list[str]:
    outcomes = [run.outcomes[match.recording] for match in matches]
    seconds = [transcription.seconds for transcription in outcomes if transcription]
    return [f"usually {median(seconds):.1f} s for a recording, {max(seconds):.1f} s at most"] if seconds else []


def _errors(points: list[list[str]], run: ModelRun, match: Match) -> int:
    return count_errors(points[match.point], run.words(match.recording))


def _matches(points: list[list[str]], runs: list[ModelRun], matches: list[Match]) -> list[str]:
    lines = ["Which recording was taken for what, in time order. Please check:"]
    for match in matches:
        line = f"{match.recording}: {_place(match)}"
        if match.counted:
            errors = ", ".join(
                f"{run.model} {_errors(points, run, match) if run.processed(match.recording) else 'FAILED'}"
                for run in runs
            )
            line += f", wrong of {len(points[match.point])} words: {errors}"
        elif failed := [run.model for run in runs if not run.processed(match.recording)]:
            line += f", FAILED with {', '.join(failed)}"
        lines.append(line)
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
        lines += [f"{run.model}: {describe(run.outcomes[match.recording])}" for run in runs]
    return lines
