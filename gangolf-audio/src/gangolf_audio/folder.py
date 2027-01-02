"""Transcription of a folder of recordings."""

import csv
import wave
from pathlib import Path

from transcribe_cpp import TranscribeError

from gangolf_audio.audio import read_wav
from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.transcriber import Transcriber, Transcription


def find_recordings(folder: Path) -> list[Path]:
    """Return the WAV files of a folder."""
    recordings = sorted(path for path in folder.glob("*") if path.suffix.casefold() == ".wav")
    if not recordings:
        raise ToolError(f"{folder} has no WAV files")
    return recordings


def transcribe_recordings(recordings: list[Path], table: Path, transcriber: Transcriber, display: Display) -> None:
    """Transcribe each recording and write one table."""
    with table.open("w", encoding="utf-8", newline="") as output:
        rows = csv.writer(output, lineterminator="\n")
        rows.writerow(["file", "text", "language", "seconds"])
        for path in recordings:
            outcome = transcribe_recording(path, transcriber, display)
            details = ("", "")
            if isinstance(outcome, Transcription):
                details = (outcome.language, f"{outcome.seconds:.1f}")
            rows.writerow([path.name, describe(outcome), *details])
    display.table(table)


def transcribe_recording(
    path: Path, transcriber: Transcriber, display: Display
) -> Transcription | ToolError | None:
    """Return what was understood, None if there is no speech, or the error if it could not be processed."""
    try:
        transcription = transcriber.transcribe(read_wav(path))
    except (OSError, EOFError, wave.Error, TranscribeError) as error:
        display.failed(path.name, error)
        return ToolError(str(error))
    display.transcribed(path.name, transcription)
    return transcription


def describe(outcome: Transcription | ToolError | None) -> str:
    """Return the text of a recording, or why there is none."""
    if isinstance(outcome, ToolError):
        return f"(failed: {outcome})"
    return outcome.text if outcome else "(no speech)"
