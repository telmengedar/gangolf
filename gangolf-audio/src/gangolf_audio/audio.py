"""Audio conversion and WAV files."""

import wave
from pathlib import Path

import numpy

MODEL_RATE = 16_000
SAMPLE_BYTES = 2
FULL_SCALE = 32_768


def to_model_rate(samples: numpy.ndarray, rate: int) -> numpy.ndarray:
    """Convert mono samples to 16 kHz."""
    length = round(len(samples) * MODEL_RATE / rate)
    if length in (0, len(samples)):
        return samples
    spectrum = numpy.fft.rfft(samples)
    converted = numpy.fft.irfft(spectrum[:length // 2 + 1], length) * (length / len(samples))
    return converted.astype(numpy.float32)


def read_wav(path: Path) -> numpy.ndarray:
    """Read the first channel of a 16-bit WAV file as 16 kHz samples."""
    with wave.open(str(path), "rb") as file:
        if file.getsampwidth() != SAMPLE_BYTES:
            raise wave.Error("only 16-bit WAV files can be read")
        frames = numpy.frombuffer(file.readframes(file.getnframes()), "<i2")
        samples = frames[::file.getnchannels()].astype(numpy.float32) / FULL_SCALE
        return to_model_rate(samples, file.getframerate())


def write_wav(path: Path, samples: numpy.ndarray) -> None:
    """Write 16 kHz samples as a mono 16-bit WAV file."""
    path.parent.mkdir(parents=True, exist_ok=True)
    frames = numpy.clip(samples * FULL_SCALE, -FULL_SCALE, FULL_SCALE - 1).astype("<i2")
    with wave.open(str(path), "wb") as file:
        file.setnchannels(1)
        file.setsampwidth(SAMPLE_BYTES)
        file.setframerate(MODEL_RATE)
        file.writeframes(frames.tobytes())
