"""Transcription of a folder of recordings."""

import csv
import wave
from pathlib import Path

from transcribe_cpp import TranscribeError

from gangolf_audio.audio import read_wav
from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.transcriber import Transcriber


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
            rows.writerow([path.name, *_row(path, transcriber, display)])
    display.table(table)


def _row(path: Path, transcriber: Transcriber, display: Display) -> list[str]:
    try:
        transcription = transcriber.transcribe(read_wav(path))
    except (OSError, EOFError, wave.Error, TranscribeError) as error:
        display.failed(path.name, error)
        return [f"(failed: {error})", "", ""]
    display.transcribed(path.name, transcription)
    if transcription is None:
        return ["(no speech)", "", ""]
    return [transcription.text, transcription.language, f"{transcription.seconds:.1f}"]
