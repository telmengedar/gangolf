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
            transcription, shown = transcribe_recording(path, transcriber, display)
            details = (transcription.language, f"{transcription.seconds:.1f}") if transcription else ("", "")
            rows.writerow([path.name, shown, *details])
    display.table(table)


def transcribe_recording(
    path: Path, transcriber: Transcriber, display: Display
) -> tuple[Transcription | None, str]:
    """Return what was understood, and the text that shows it or says why there is none."""
    try:
        transcription = transcriber.transcribe(read_wav(path))
    except (OSError, EOFError, wave.Error, TranscribeError) as error:
        display.failed(path.name, error)
        return None, f"(failed: {error})"
    display.transcribed(path.name, transcription)
    return transcription, transcription.text if transcription else "(no speech)"
