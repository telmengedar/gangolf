"""Speaking texts in the voice of a target."""

import time
from pathlib import Path

from gangolf_audio.cleanup import clean_up
from gangolf_audio.config import Configuration
from gangolf_audio.display import COMMAND, Display
from gangolf_audio.errors import ToolError
from gangolf_audio.language import language_of
from gangolf_audio.models import HUGGING_FACE, ModelStore
from gangolf_audio.outputs import list_outputs, voice_output
from gangolf_audio.player import play
from gangolf_audio.speech_models import SPEECH_MODELS

SAMPLES = (
    "This is how I sound on your stream. The pull request is ready, and the notes are in DiVoid.",
    "So klinge ich in deinem Stream. Der Pull Request ist fertig, und die Notizen stehen in DiVoid.",
)


def say(speaker: str, texts: list[str], configuration: Configuration, models: Path, display: Display) -> None:
    """Clean up texts and speak them on the voice output of the speaker and the listening output."""
    voice = configuration.voices.get(speaker)
    if voice is None:
        display.not_spoken(speaker, "no voice is set for this name")
        return
    readable = []
    for text in texts:
        try:
            readable.append(clean_up(text))
        except ToolError as refusal:
            display.not_spoken(speaker, str(refusal))
    if not readable:
        return

    outputs = _outputs(speaker, configuration.listen_on, display)
    loading = time.monotonic()
    store = ModelStore(models / voice.model, HUGGING_FACE, display.download)
    model = SPEECH_MODELS[voice.model].load(store)
    display.speech_model(voice.model, time.monotonic() - loading)
    for text in readable:
        started = time.monotonic()
        failed = play(
            outputs,
            model.sample_rate,
            model.speak(text, voice.voice, language_of(text)),
            lambda: display.speaking(speaker, time.monotonic() - started),
        )
        if outputs[0] in failed:
            raise ToolError(f"the sound could not be played on Voice {speaker}")
        if failed:
            display.not_heard(configuration.listen_on)


def _outputs(speaker: str, listen_on: str, display: Display) -> list[str]:
    present = {output.name for output in list_outputs()}
    if voice_output(speaker) not in present:
        raise ToolError(f"there is no output Voice {speaker}. Create it with: {COMMAND} outputs")
    if listen_on in present:
        return [voice_output(speaker), listen_on]
    if listen_on:
        display.not_heard(listen_on)
    else:
        display.listening_output_unset()
    return [voice_output(speaker)]
