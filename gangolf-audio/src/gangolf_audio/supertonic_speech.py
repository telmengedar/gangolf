"""Speech from the Supertonic model, computed on the CPU."""

from collections.abc import Iterator
from pathlib import Path

import numpy
from supertonic import TTS

from gangolf_audio.errors import ToolError
from gangolf_audio.sentences import sentences_of

THREADS = 4
PAUSE_SECONDS = 0.2


class SupertonicSpeech:
    """A loaded Supertonic model."""

    def __init__(self, folder: Path) -> None:
        self._model = TTS(model="supertonic-3", model_dir=folder, auto_download=False, intra_op_num_threads=THREADS)
        self.sample_rate = self._model.sample_rate

    def speak(self, text: str, voice: str, language: str) -> Iterator[numpy.ndarray]:
        """Yield the sound of a text, one sentence after the other, so that it can start early."""
        style = self._model.get_voice_style(voice)
        pause = numpy.zeros(int(self.sample_rate * PAUSE_SECONDS), numpy.float32)
        spoken = 0
        for sentence in map(self._known_characters, sentences_of(text)):
            if not any(character.isalnum() for character in sentence):
                continue
            wave, _ = self._model.synthesize(sentence, style, lang=language)
            if spoken:
                yield pause
            spoken += 1
            yield wave[0]
        if not spoken:
            raise ToolError("the model knows no character of this text")

    def _known_characters(self, sentence: str) -> str:
        _, unknown = self._model.model.text_processor.validate_text(sentence)
        return sentence.translate(dict.fromkeys(map(ord, unknown), " "))
