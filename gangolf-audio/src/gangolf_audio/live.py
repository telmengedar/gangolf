"""Push-to-talk until the user ends it."""

import time
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
from pathlib import Path
from queue import Empty, SimpleQueue

from gangolf_audio.audio import to_model_rate, write_wav
from gangolf_audio.config import Configuration
from gangolf_audio.display import Display
from gangolf_audio.errors import ToolError
from gangolf_audio.microphone import RATE, Microphone
from gangolf_audio.recorder import Recorder, Recording
from gangolf_audio.sender import Sender
from gangolf_audio.transcriber import Transcriber
from gangolf_audio.x11_keys import X11Keys

LOST_SECONDS = 2


class Live:
    """Connects keys, microphone, recorder, transcriber and sender."""

    def __init__(
        self,
        configuration: Configuration,
        transcriber: Transcriber,
        sender: Sender,
        display: Display,
        recordings: Path,
    ) -> None:
        self._configuration = configuration
        self._transcriber = transcriber
        self._sender = sender
        self._display = display
        self._recordings = recordings
        self._events: SimpleQueue = SimpleQueue()

    def run(self, keys: X11Keys) -> None:
        """Record, transcribe and send until Ctrl+C."""
        microphone = self._open_microphone()
        keys.listen(self._reporter(Recorder.press), self._reporter(Recorder.release))
        self._display.ready(self._configuration, microphone.name, self._recordings)
        with ThreadPoolExecutor(max_workers=1) as worker:
            while True:
                recorder = Recorder(
                    RATE,
                    self._display,
                    lambda recording: worker.submit(self.process, recording, datetime.now()),
                )
                self._record(recorder)
                recorder.finish()
                self._display.microphone_lost()
                microphone.close()
                microphone = self._reopen_microphone()
                self._display.microphone_back(microphone.name)

    def process(self, recording: Recording, ended: datetime) -> None:
        """Keep, transcribe, show and send one recording."""
        target = recording.target
        self._display.transcribing(target)
        samples = to_model_rate(recording.samples, recording.rate)
        try:
            if self._configuration.keep_recordings:
                name = "".join(letter if letter.isalnum() else "_" for letter in target.name)
                write_wav(self._recordings / f"{ended:%Y%m%d-%H%M%S-%f}-{name}.wav", samples)
            transcription = self._transcriber.transcribe(samples)
            self._display.transcribed(target.name, transcription)
            if transcription is not None:
                self._sender.send(target, transcription.text)
        except Exception as error:
            self._display.failed(target.name, error)

    def _reporter(self, action):
        return lambda value: self._events.put((action, value))

    def _open_microphone(self) -> Microphone:
        return Microphone(self._configuration.microphone, self._reporter(Recorder.listen))

    def _reopen_microphone(self) -> Microphone:
        shown = ""
        while True:
            time.sleep(LOST_SECONDS)
            try:
                microphone = self._open_microphone()
            except ToolError as error:
                if str(error) != shown:
                    shown = str(error)
                    self._display.microphone_unavailable(shown)
                continue
            while not self._events.empty():
                self._events.get()
            return microphone

    def _record(self, recorder: Recorder) -> None:
        heard = time.monotonic()
        while time.monotonic() - heard < LOST_SECONDS:
            try:
                action, value = self._events.get(timeout=LOST_SECONDS)
            except Empty:
                return
            action(recorder, value)
            if action is Recorder.listen:
                heard = time.monotonic()
