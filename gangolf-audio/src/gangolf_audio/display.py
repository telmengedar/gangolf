"""The terminal lines."""

from pathlib import Path

from gangolf_audio.config import Configuration, Target
from gangolf_audio.transcriber import Transcription

COMMAND = "uv run --project gangolf-audio gangolf-audio"


class Display:
    """Prints one line for each state."""

    def configuration(self, path: Path) -> None:
        """Name the configuration file."""
        self._line(f"Configuration: {path}")

    def download(self, name: str, received: int, size: int) -> None:
        """Show the progress of a download."""
        self._line(f"Downloading {name}: {received / 10**6:.0f} of {size / 10**6:.0f} MB")

    def loading(self, name: str) -> None:
        """Say that the model is being loaded and prepared."""
        self._line(f"Loading {name}. The first start on a graphics card can take a few minutes")

    def prepared(self, done: int, lengths: int) -> None:
        """Say how many recording lengths the model is prepared for."""
        self._line(f"Prepared {done} of {lengths}")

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

    def sent(self, target: str) -> None:
        """Say that a target has confirmed a line."""
        self._line(f"{target}: sent")

    def not_sent(self, target: str, reason: str) -> None:
        """Say that a line did not reach its target."""
        self._line(f"{target}: NOT SENT ({reason})")

    def unclear(self, target: str, reason: str) -> None:
        """Say that a line may have reached its target."""
        self._line(f"{target}: UNCLEAR, it may have arrived ({reason})")

    def resending(self, target: str, text: str) -> None:
        """Show an unsent line that is being sent once more."""
        self._line(f"resending → {target}: {text}")

    def waiting(self, count: int) -> None:
        """Say how many lines are unsent."""
        self._line(f"Unsent lines: {count}" + (f". Send them with: {COMMAND} resend" if count else ""))

    def api_key_missing(self, target: str) -> None:
        """Say that nothing can be sent to a target."""
        self._line(f"No API key for {target}, its lines are not sent. Store one with: {COMMAND} login {target}")

    def api_key_checking(self, target: str) -> None:
        """Say that the server is being asked about an API key."""
        self._line(f"API key for {target}: asking the server")

    def api_key_stored(self, target: str, doubt: str | None) -> None:
        """Say that an API key was stored, and why it could not be checked."""
        self._line(f"API key for {target} stored, " + (f"NOT CHECKED ({doubt})" if doubt else "the server accepts it"))

    def api_key_refused(self, target: str, reason: str) -> None:
        """Say that an API key does not work and was not stored."""
        self._line(f"API key for {target} REFUSED ({reason}), not stored")

    def api_key_unchanged(self, target: str) -> None:
        """Say that no API key was given."""
        self._line(f"API key for {target} unchanged")

    def failed(self, source: str, error: Exception) -> None:
        """Show that a recording could not be processed."""
        self._line(f"{source}: FAILED, {error}")

    def microphone_lost(self) -> None:
        """Say that no audio arrives any more."""
        self._line("microphone lost, trying to open it again")

    def microphone_unavailable(self, reason: str) -> None:
        """Say why the microphone does not open again yet."""
        self._line(f"still waiting: {reason}")

    def microphones(self, labels: list[str]) -> None:
        """Number the sources to choose from."""
        for number, label in enumerate(labels, 1):
            self._line(f"{number}  {label}")

    def microphone_stored(self, name: str) -> None:
        """Say which microphone the next start uses."""
        self._line(f"Microphone stored: {name}. The next start uses it")

    def microphone_back(self, microphone: str) -> None:
        """Say that audio arrives again."""
        self._line(f"Microphone: {microphone}")

    def voice_outputs(self, speakers: list[str], path: Path) -> None:
        """Name the voice outputs and the PipeWire file that creates them."""
        self._line(f"Outputs {', '.join(f'Voice {speaker}' for speaker in speakers)}: ready, and written to {path}")

    def outputs(self, labels: list[str]) -> None:
        """Number the outputs to choose from."""
        for number, label in enumerate(labels, 1):
            self._line(f"{number}  {label}")

    def listening_output_stored(self, name: str) -> None:
        """Say where the voices are heard from now on."""
        self._line(f"You listen on: {name}")

    def speech_model(self, name: str, seconds: float) -> None:
        """Say how long the speech model took to be ready."""
        self._line(f"Speech model {name} ready after {seconds:.1f} s")

    def speaking(self, speaker: str, seconds: float) -> None:
        """Say that a voice has started, and how long its first sound took."""
        self._line(f"{speaker}: speaking, first sound after {seconds:.1f} s")

    def not_spoken(self, speaker: str, reason: str) -> None:
        """Say why a text is not spoken."""
        self._line(f"{speaker}: NOT SPOKEN ({reason})")

    def listening_output_unset(self) -> None:
        """Say that only the audience hears the voices."""
        self._line(f"You do not hear the voices: no listening output is set. Choose one with: {COMMAND} outputs")

    def not_heard(self, name: str) -> None:
        """Say that the voice did not reach the listening output."""
        self._line(f"You do not hear it: {name} is not there. Choose another one with: {COMMAND} outputs")

    def measuring(self, title: str) -> None:
        """Name the part of the measurement that is running."""
        self._line(f"Measuring: {title}")

    def pausing(self, seconds: float) -> None:
        """Say that the measurement waits on purpose."""
        self._line(f"Pause of {seconds} s, then one more time is measured")

    def measuring_ended_early(self, title: str) -> None:
        """Say that a part of the measurement did not reach its end."""
        self._line(f"ENDED EARLY: {title}. The times until then are kept")

    def measured(self, path: Path) -> None:
        """Name the file with the measured times."""
        self._line(f"Measurement: {path}")

    def table(self, path: Path) -> None:
        """Name the written table."""
        self._line(f"Table: {path}")

    def comparison(self, summary: list[str], path: Path) -> None:
        """Show the result of a comparison and name the written file."""
        self._line("\n".join(["", *summary, "", f"Comparison, to paste or send: {path}"]))

    def _line(self, text: str) -> None:
        print(f"{text}\n", end="", flush=True)
