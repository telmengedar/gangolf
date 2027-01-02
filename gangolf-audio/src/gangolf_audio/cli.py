"""The command line."""

import argparse
import sys
from pathlib import Path

from transcribe_cpp import TranscribeError

from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.comparison import compare
from gangolf_audio.config import Configuration, Target, load_configuration, store_setting
from gangolf_audio.display import Display
from gangolf_audio.engine import load_engine
from gangolf_audio.errors import ToolError
from gangolf_audio.folder import find_recordings, transcribe_recordings
from gangolf_audio.hidden_input import hidden_input
from gangolf_audio.live import Live
from gangolf_audio.login import log_in
from gangolf_audio.measurement import measure
from gangolf_audio.models import HUGGING_FACE, MODELS, SPEECH_CHECK, ModelStore
from gangolf_audio.outputs import Output, create_outputs, list_outputs, voice_output
from gangolf_audio.say import SAMPLES, say
from gangolf_audio.sender import Sender
from gangolf_audio.sources import Source, find_source, list_sources
from gangolf_audio.transcriber import Transcriber
from gangolf_audio.x11_keys import X11Keys


def main() -> None:
    """Run the tool."""
    arguments = _parse()
    display = Display()
    try:
        path = _configuration_folder() / "config.toml"
        configuration = load_configuration(path)
        display.configuration(path)
        if arguments.command == "transcribe":
            _transcribe_folder(arguments.folder, arguments.model or configuration.model, configuration, display)
        elif arguments.command == "microphone":
            _choose_microphone(path, display)
        elif arguments.command == "outputs":
            _set_up_outputs(path, configuration, display)
        elif arguments.command == "say":
            _say(arguments.speaker, arguments.text, configuration, display)
        elif arguments.command == "compare":
            _compare(configuration, display)
        elif arguments.command == "measure":
            _measure(configuration, display)
        elif arguments.command == "setup":
            _log_in(configuration.targets, display)
        elif arguments.command == "login":
            _log_in([_find_target(arguments.target, configuration)], display)
        elif arguments.command == "resend":
            _resend(configuration, display)
        else:
            _listen(configuration, display)
    except (ToolError, OSError, TranscribeError) as error:
        sys.exit(f"gangolf-audio: {error}")
    except (KeyboardInterrupt, EOFError):
        pass


def _parse() -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="gangolf-audio", description="Hold a key, speak, release: the text is sent.")
    commands = parser.add_subparsers(dest="command")
    commands.add_parser("outputs", help="create the voice outputs and choose where you listen")
    speak = commands.add_parser("say", help="speak a text, or a sample in English and German, in the voice of a target")
    speak.add_argument("speaker")
    speak.add_argument("text", nargs="?")
    transcribe = commands.add_parser("transcribe", help="transcribe every WAV file of a folder")
    transcribe.add_argument("folder", type=Path)
    transcribe.add_argument("--model", choices=MODELS)
    commands.add_parser("microphone", help="list the microphones and choose one")
    commands.add_parser("compare", help="count the word errors of all models over the kept recordings")
    commands.add_parser("measure", help="measure the waiting times of the model with silence and write them to a file")
    commands.add_parser("setup", help="ask for the API keys of all targets, check and store them")
    login = commands.add_parser("login", help="do the same for one target")
    login.add_argument("target")
    commands.add_parser("resend", help="send the unsent lines once more")
    return parser.parse_args()


def _listen(configuration: Configuration, display: Display) -> None:
    keys = X11Keys(configuration.targets)
    find_source(configuration.microphone)
    transcriber, _ = _load(configuration.model, configuration, display)
    api_keys = _api_keys()
    for target in configuration.targets:
        if api_keys.read(target.name) is None:
            display.api_key_missing(target.name)
    sender = Sender(api_keys, _data_folder() / "unsent", display)
    display.waiting(len(sender.waiting()))
    Live(configuration, transcriber, sender, display, _data_folder() / "recordings").run(keys)


def _choose_microphone(path: Path, display: Display) -> None:
    sources = list_sources()
    display.microphones([source.label for source in sources])
    source = _chosen("Number of the microphone", sources)
    if source is None:
        return
    same = [other for other in sources if other.description == source.description]
    store_setting(path, "microphone", source.name if len(same) > 1 else source.description)
    display.microphone_stored(source.label)


def _set_up_outputs(path: Path, configuration: Configuration, display: Display) -> None:
    speakers = [target.name for target in configuration.targets]
    pipewire_file = Path.home() / ".config" / "pipewire" / "pipewire.conf.d" / "50-gangolf-audio.conf"
    create_outputs(speakers, pipewire_file)
    display.voice_outputs(speakers, pipewire_file)
    voices = {voice_output(speaker) for speaker in speakers}
    outputs = [output for output in list_outputs() if output.name not in voices]
    display.outputs([output.label for output in outputs])
    output = _chosen("Number of the output you listen on", outputs)
    if output is None:
        return
    store_setting(path, "listen_on", output.name)
    display.listening_output_stored(output.label)


def _chosen(question: str, choices: list[Source] | list[Output]) -> Source | Output | None:
    answer = input(f"{question} (Enter alone changes nothing): ").strip()
    if not answer:
        return None
    numbered = {str(number): choice for number, choice in enumerate(choices, 1)}
    if answer not in numbered:
        raise ToolError(f"{answer} is not a number of this list, nothing was changed")
    return numbered[answer]


def _say(speaker: str, text: str | None, configuration: Configuration, display: Display) -> None:
    _find_target(speaker, configuration)
    store = ModelStore(_data_folder() / "models" / configuration.speech_model, HUGGING_FACE, display.download)
    say(speaker, [text] if text is not None else list(SAMPLES), configuration, store, display)


def _log_in(targets: list[Target], display: Display) -> None:
    with hidden_input():
        for target in targets:
            log_in(target, _api_keys(), display)


def _find_target(name: str, configuration: Configuration) -> Target:
    targets = {target.name: target for target in configuration.targets}
    if name not in targets:
        raise ToolError(f"the settings have no target {name}, there are: {', '.join(targets)}")
    return targets[name]


def _resend(configuration: Configuration, display: Display) -> None:
    sender = Sender(_api_keys(), _data_folder() / "unsent", display)
    sender.resend(configuration.targets)
    display.waiting(len(sender.waiting()))


def _transcribe_folder(folder: Path, model: str, configuration: Configuration, display: Display) -> None:
    recordings = find_recordings(folder)
    transcriber, _ = _load(model, configuration, display)
    transcribe_recordings(recordings, folder / f"transcripts-{model}.csv", transcriber, display)


def _compare(configuration: Configuration, display: Display) -> None:
    compare(
        _data_folder() / "reference.txt",
        _data_folder() / "recordings",
        _data_folder() / "comparison.txt",
        lambda model: _load(model, configuration, display),
        display,
    )


def _measure(configuration: Configuration, display: Display) -> None:
    report = _data_folder() / "measurement.txt"
    hints = _hints(configuration.model, configuration)
    measure(*_fetch(configuration.model, display), hints, configuration.language, report, display)
    display.measured(report)


def _load(model: str, configuration: Configuration, display: Display) -> tuple[Transcriber, str]:
    speech_check, speech_model = _fetch(model, display)
    display.loading(model)
    hints = _hints(model, configuration)
    engine = load_engine(speech_check, speech_model, hints, configuration.language, display.prepared)
    display.model(model, engine.device)
    corrections = {}
    if not MODELS[model].takes_names:
        corrections = {
            heard: name for heard, name in configuration.corrections.items() if name in configuration.names
        }
    transcriber = Transcriber(engine.speech_check, engine.session, hints, corrections, configuration.language)
    return transcriber, engine.device


def _hints(model: str, configuration: Configuration) -> list[str]:
    return configuration.names if MODELS[model].takes_names else []


def _fetch(model: str, display: Display) -> tuple[Path, Path]:
    store = ModelStore(_data_folder() / "models", HUGGING_FACE, display.download)
    return store.fetch(SPEECH_CHECK), store.fetch(MODELS[model])


def _api_keys() -> ApiKeys:
    return ApiKeys(_configuration_folder() / "api-keys.json")


def _configuration_folder() -> Path:
    return Path.home() / ".config" / "gangolf-audio"


def _data_folder() -> Path:
    return Path.home() / ".local" / "share" / "gangolf-audio"
