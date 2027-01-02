"""The command line."""

import argparse
import sys
from getpass import getpass
from pathlib import Path

from transcribe_cpp import TranscribeError

from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.config import Configuration, load_configuration
from gangolf_audio.display import Display
from gangolf_audio.engine import load_engine
from gangolf_audio.errors import ToolError
from gangolf_audio.folder import find_recordings, transcribe_recordings
from gangolf_audio.live import Live
from gangolf_audio.microphone import load_sounddevice
from gangolf_audio.models import HUGGING_FACE, MODELS, SPEECH_CHECK, ModelStore
from gangolf_audio.sender import Sender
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
        elif arguments.command == "login":
            _login(arguments.target, configuration, display)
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
    transcribe = commands.add_parser("transcribe", help="transcribe every WAV file of a folder")
    transcribe.add_argument("folder", type=Path)
    transcribe.add_argument("--model", choices=MODELS)
    login = commands.add_parser("login", help="store the API key of a target")
    login.add_argument("target")
    commands.add_parser("resend", help="send the unsent lines once more")
    return parser.parse_args()


def _listen(configuration: Configuration, display: Display) -> None:
    keys = X11Keys(configuration.targets)
    load_sounddevice()
    transcriber = _load(configuration.model, configuration, display)
    api_keys = _api_keys()
    for target in configuration.targets:
        if api_keys.read(target.name) is None:
            display.api_key_missing(target.name)
    sender = Sender(api_keys, _data_folder() / "unsent", display)
    display.waiting(len(sender.waiting()))
    Live(configuration, transcriber, sender, display, _data_folder() / "recordings").run(keys)


def _login(name: str, configuration: Configuration, display: Display) -> None:
    names = [target.name for target in configuration.targets]
    if name not in names:
        raise ToolError(f"the settings have no target {name}, there are: {', '.join(names)}")
    _api_keys().store(name, getpass(f"API key for {name}: ").strip())
    display.api_key_stored(name)


def _resend(configuration: Configuration, display: Display) -> None:
    sender = Sender(_api_keys(), _data_folder() / "unsent", display)
    sender.resend(configuration.targets)
    display.waiting(len(sender.waiting()))


def _transcribe_folder(folder: Path, model: str, configuration: Configuration, display: Display) -> None:
    recordings = find_recordings(folder)
    transcriber = _load(model, configuration, display)
    transcribe_recordings(recordings, folder / f"transcripts-{model}.csv", transcriber, display)


def _load(model: str, configuration: Configuration, display: Display) -> Transcriber:
    store = ModelStore(_data_folder() / "models", HUGGING_FACE, display.download)
    engine = load_engine(store.fetch(SPEECH_CHECK), store.fetch(MODELS[model]))
    display.model(model, engine.device)
    return Transcriber(engine.speech_check, engine.session, configuration.names, configuration.language)


def _api_keys() -> ApiKeys:
    return ApiKeys(_configuration_folder() / "api-keys.json")


def _configuration_folder() -> Path:
    return Path.home() / ".config" / "gangolf-audio"


def _data_folder() -> Path:
    return Path.home() / ".local" / "share" / "gangolf-audio"
