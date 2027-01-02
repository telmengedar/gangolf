"""Speaking texts in the voice of a target."""

import time
from pathlib import Path

from gangolf_audio.cleanup import clean_up
from gangolf_audio.config import Configuration
from gangolf_audio.display import COMMAND, Display
from gangolf_audio.errors import ToolError
from gangolf_audio.language import language_of
from gangolf_audio.models import HUGGING_FACE, ModelStore
from gangolf_audio.outputs import list_outputs
from gangolf_audio.player import play
from gangolf_audio.speech_models import SPEECH_MODELS

SAMPLES = (
    "This is how I sound on your stream. The pull request is ready, and the notes are in DiVoid.",
    "So klinge ich in deinem Stream. Der Pull Request ist fertig, und die Notizen stehen in DiVoid.",
)


def say(speaker: str, texts: list[str], configuration: Configuration, models: Path, display: Display) -> None:
    """Clean up texts and speak them on the chosen output, each in the voice set for its language."""
    spoken = []
    for text in texts:
        try:
            readable = clean_up(text)
        except ToolError as refusal:
            display.not_spoken(speaker, str(refusal))
            continue
        language = language_of(readable)
        voice = configuration.voices.get(speaker, {}).get(language)
        if voice is None:
            display.not_spoken(speaker, f"no voice is set for this name in {language}")
            continue
        spoken.append((readable, language, voice))
    if not spoken:
        return

    output = _output(configuration.play_on)
    loaded = {}
    for name in {voice.model for _, _, voice in spoken}:
        loading = time.monotonic()
        store = ModelStore(models / name, HUGGING_FACE, display.download)
        voices = {voice.voice for _, _, voice in spoken if voice.model == name}
        loaded[name] = SPEECH_MODELS[name].load(store, voices, configuration.pronunciations)
        display.speech_model(name, time.monotonic() - loading)
    for text, language, voice in spoken:
        model = loaded[voice.model]
        started = time.monotonic()
        complete = play(
            output,
            model.sample_rate,
            model.speak(text, voice.voice, language),
            lambda: display.speaking(speaker, time.monotonic() - started),
        )
        if not complete:
            raise ToolError(f"the sound could not be played on {output}")


def _output(play_on: str) -> str:
    if not play_on:
        raise ToolError(f"no output is chosen for the voices. Choose one with: {COMMAND} outputs")
    if play_on not in {output.name for output in list_outputs()}:
        raise ToolError(f"the output {play_on} is not there. Choose another one with: {COMMAND} outputs")
    return play_on
