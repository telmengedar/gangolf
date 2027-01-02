import csv
import wave
from pathlib import Path

import numpy
import pytest

from gangolf_audio.audio import write_wav
from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.folder import find_recordings, transcribe_recordings
from gangolf_audio.transcriber import Transcription


class LengthTranscriber:
    """A transcriber that answers with the length of the audio, or nothing for silence."""

    def transcribe(self, samples: numpy.ndarray) -> Transcription | None:
        return Transcription(f'{len(samples)} "samples", read', "en", 1.25) if samples.any() else None


def write_stereo(path: Path, rate: int) -> None:
    with wave.open(str(path), "wb") as file:
        file.setparams((2, 2, rate, 0, "NONE", ""))
        file.writeframes(numpy.full(rate * 2, 1000, "<i2").tobytes())


def test_transcribe_recordings_when_files_differ_writes_one_row_for_each(tmp_path: Path) -> None:
    write_wav(tmp_path / "a.wav", numpy.full(8000, 0.5, numpy.float32))
    write_wav(tmp_path / "b.wav", numpy.zeros(8000, numpy.float32))
    (tmp_path / "c.wav").write_bytes(b"no audio")
    write_stereo(tmp_path / "d.WAV", 48_000)
    table = tmp_path / "table.csv"

    transcribe_recordings(find_recordings(tmp_path), table, LengthTranscriber(), Display())

    with table.open(newline="") as file:
        heading, first, silent, broken, stereo = csv.reader(file)
    assert heading == ["file", "text", "language", "seconds"]
    assert first == ["a.wav", '8000 "samples", read', "en", "1.2"]
    assert silent == ["b.wav", "(no speech)", "", ""]
    assert broken[0] == "c.wav"
    assert broken[1].startswith("(failed: ")
    assert stereo == ["d.WAV", '16000 "samples", read', "en", "1.2"]


def test_find_recordings_when_there_are_none_says_so(tmp_path: Path) -> None:
    with pytest.raises(ToolError, match="has no WAV files"):
        find_recordings(tmp_path)
