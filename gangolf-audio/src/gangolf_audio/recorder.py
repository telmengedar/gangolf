"""Recording while a key is held."""

from collections.abc import Callable
from dataclasses import dataclass

import numpy

from gangolf_audio.config import Target
from gangolf_audio.display import Display

BEFORE_SECONDS = 0.3
AFTER_SECONDS = 0.15
LIMIT_SECONDS = 120


@dataclass(frozen=True)
class Recording:
    """What was said to a target."""

    target: Target
    samples: numpy.ndarray
    rate: int


class Recorder:
    """Turns microphone blocks and key events into recordings."""

    def __init__(self, rate: int, display: Display, deliver: Callable[[Recording], None]) -> None:
        self._rate = rate
        self._display = display
        self._deliver = deliver
        self._before = numpy.zeros(0, numpy.float32)
        self._target: Target | None = None
        self._blocks: list[numpy.ndarray] = []
        self._held = False
        self._after = 0
        self._limit_reached = False
        self._ignored: set[Target] = set()

    def press(self, target: Target) -> None:
        """Start a recording, or continue the one just released."""
        if self._target is None:
            self._target = target
            self._blocks = [self._before]
            self._before = self._before[:0]
            self._limit_reached = False
            self._ignored = set()
            self._display.recording(target)
        if target == self._target:
            self._held = True
        elif target not in self._ignored:
            self._ignored.add(target)
            self._display.ignored(target, self._target)

    def release(self, target: Target) -> None:
        """Let the recording of the target end shortly after."""
        if target == self._target:
            self._held = False
            self._after = round(AFTER_SECONDS * self._rate)

    def listen(self, block: numpy.ndarray) -> None:
        """Take one block of mono samples."""
        if self._target is None:
            self._before = numpy.concatenate([self._before, block])[-round(BEFORE_SECONDS * self._rate):]
            return
        if not self._limit_reached:
            self._blocks.append(block)
            if sum(map(len, self._blocks)) >= LIMIT_SECONDS * self._rate:
                self._limit_reached = True
                self._display.limit_reached(LIMIT_SECONDS)
                self._hand_over(self._target)
        if not self._held:
            self._after -= len(block)
            if self._after <= 0:
                self.finish()

    def finish(self) -> None:
        """End a running recording now."""
        if self._target is not None and not self._limit_reached:
            self._hand_over(self._target)
        self._target = None

    def _hand_over(self, target: Target) -> None:
        samples = numpy.concatenate(self._blocks)[:LIMIT_SECONDS * self._rate]
        self._deliver(Recording(target, samples, self._rate))
