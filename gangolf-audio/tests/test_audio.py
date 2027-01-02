from pathlib import Path

import numpy
import pytest

from gangolf_audio.audio import read_wav, to_model_rate, write_wav


def tone(frequency: int, rate: int) -> numpy.ndarray:
    return (0.5 * numpy.sin(2 * numpy.pi * frequency * numpy.arange(rate) / rate)).astype(numpy.float32)


@pytest.mark.parametrize("rate", [8_000, 44_100, 48_000])
def test_to_model_rate_when_the_rate_differs_keeps_the_tone(rate: int) -> None:
    converted = to_model_rate(tone(440, rate), rate)

    assert converted.dtype == numpy.float32
    assert numpy.allclose(converted, tone(440, 16_000), atol=0.001)


def test_to_model_rate_when_a_tone_is_too_high_removes_it() -> None:
    assert numpy.abs(to_model_rate(tone(12_000, 48_000), 48_000)).max() < 0.001


def test_write_wav_when_read_again_gives_the_same_samples(tmp_path: Path) -> None:
    samples = numpy.array([0, 0.5, -1, 2], numpy.float32)

    write_wav(tmp_path / "new" / "a.wav", samples)

    assert numpy.allclose(read_wav(tmp_path / "new" / "a.wav"), [0, 0.5, -1, 1], atol=0.0001)
