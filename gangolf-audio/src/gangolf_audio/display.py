"""The terminal lines."""

from pathlib import Path

from gangolf_audio.config import Configuration, Target
from gangolf_audio.transcriber import Transcription


class Display:
    """Prints one line for each state."""

    def configuration(self, path: Path) -> None:
        """Name the configuration file."""
        self._line(f"Configuration: {path}")

    def download(self, name: str, received: int, size: int) -> None:
        """Show the progress of a download."""
        self._line(f"Downloading {name}: {received / 10**6:.0f} of {size / 10**6:.0f} MB")

    def model(self, name: str, device: str) -> None:
        """Name the loaded model and its device."""
        self._line(f"Model {name} on {device}")

    def ready(self, configuration: Configuration, microphone: str, recordings: Path) -> None:
        """Say that keys are active."""
        if configuration.keep_recordings:
            self._line(f"Recordings are being kept in {recordings}")
        self._line(f"Microphone: {microphone}")
        keys = ", ".join(f"{target.key} for {target.name}" for target in configuration.targets)
        self._line(f"Ready. Hold {keys}. Ctrl+C ends.")

    def recording(self, target: Target) -> None:
        """Say that a recording has started."""
        self._line(f"REC → {target.name}")

    def ignored(self, target: Target, current: Target) -> None:
        """Say that a second key was ignored."""
        self._line(f"{target.key} ignored, recording for {current.name}")

    def limit_reached(self, seconds: int) -> None:
        """Say that a recording was ended by its limit."""
        self._line(f"Recording ended after {seconds} s")

    def transcribing(self, target: Target) -> None:
        """Say that a recording is being transcribed."""
        self._line(f"transcribing → {target.name}")

    def transcribed(self, source: str, transcription: Transcription | None) -> None:
        """Show what was understood."""
        if transcription is None:
            self._line(f"{source}: no speech")
        else:
            language = transcription.language or "language not reported"
            self._line(f"{source}: {transcription.text} ({language}, {transcription.seconds:.1f} s)")

    def failed(self, source: str, error: Exception) -> None:
        """Show that a recording could not be processed."""
        self._line(f"{source}: FAILED, {error}")

    def microphone_lost(self) -> None:
        """Say that no audio arrives any more."""
        self._line("microphone lost, trying to open it again")

    def microphone_back(self, microphone: str) -> None:
        """Say that audio arrives again."""
        self._line(f"Microphone: {microphone}")

    def table(self, path: Path) -> None:
        """Name the written table."""
        self._line(f"Table: {path}")

    def _line(self, text: str) -> None:
        print(f"{text}\n", end="", flush=True)
