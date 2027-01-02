"""The command line."""

import argparse
import sys
from pathlib import Path

from transcribe_cpp import TranscribeError

from gangolf_audio.config import Configuration, load_configuration
from gangolf_audio.display import Display
from gangolf_audio.engine import load_engine
from gangolf_audio.errors import ToolError
from gangolf_audio.folder import find_recordings, transcribe_recordings
from gangolf_audio.live import Live
from gangolf_audio.microphone import load_sounddevice
from gangolf_audio.models import HUGGING_FACE, MODELS, SPEECH_CHECK, ModelStore
from gangolf_audio.transcriber import Transcriber
from gangolf_audio.x11_keys import X11Keys


def main() -> None:
    """Run the tool."""
    arguments = _parse()
    display = Display()
    try:
        path = Path.home() / ".config" / "gangolf-audio" / "config.toml"
        configuration = load_configuration(path)
        display.configuration(path)
        if arguments.command == "transcribe":
            _transcribe_folder(arguments.folder, arguments.model or configuration.model, configuration, display)
        else:
            _listen(configuration, display)
    except (ToolError, OSError, TranscribeError) as error:
        sys.exit(f"gangolf-audio: {error}")
    except KeyboardInterrupt:
        pass


def _parse() -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="gangolf-audio", description="Hold a key, speak, release, read.")
    commands = parser.add_subparsers(dest="command")
    transcribe = commands.add_parser("transcribe", help="transcribe every WAV file of a folder")
    transcribe.add_argument("folder", type=Path)
    transcribe.add_argument("--model", choices=MODELS)
    return parser.parse_args()


def _listen(configuration: Configuration, display: Display) -> None:
    keys = X11Keys(configuration.targets)
    load_sounddevice()
    transcriber = _load(configuration.model, configuration, display)
    Live(configuration, transcriber, display, _data_folder() / "recordings").run(keys)


def _transcribe_folder(folder: Path, model: str, configuration: Configuration, display: Display) -> None:
    recordings = find_recordings(folder)
    transcriber = _load(model, configuration, display)
    transcribe_recordings(recordings, folder / f"transcripts-{model}.csv", transcriber, display)


def _load(model: str, configuration: Configuration, display: Display) -> Transcriber:
    store = ModelStore(_data_folder() / "models", HUGGING_FACE, display.download)
    engine = load_engine(store.fetch(SPEECH_CHECK), store.fetch(MODELS[model]))
    display.model(model, engine.device)
    return Transcriber(engine.speech_check, engine.session, configuration.names, configuration.language)


def _data_folder() -> Path:
    return Path.home() / ".local" / "share" / "gangolf-audio"
