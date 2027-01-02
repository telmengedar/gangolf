"""Hiding what is typed."""

import os
import signal
import sys
import termios
from collections.abc import Iterator
from contextlib import contextmanager

from gangolf_audio.errors import ToolError

ENDING_SIGNALS = (signal.SIGTERM, signal.SIGHUP, signal.SIGQUIT)
LOCAL_MODES = 3


@contextmanager
def hidden_input() -> Iterator[None]:
    """Keep the terminal from showing what is typed, and discard at the end what nobody has read."""
    try:
        terminal = os.open("/dev/tty", os.O_RDWR | os.O_NOCTTY)
    except OSError as error:
        raise ToolError("there is no terminal that can hide what you type") from error
    shown = termios.tcgetattr(terminal)
    hidden = shown.copy()
    hidden[LOCAL_MODES] &= ~(termios.ECHO | termios.ECHONL)
    handlers = {number: signal.signal(number, _end) for number in ENDING_SIGNALS}
    try:
        termios.tcsetattr(terminal, termios.TCSAFLUSH, hidden)
        yield
    finally:
        termios.tcsetattr(terminal, termios.TCSAFLUSH, shown)
        os.close(terminal)
        for number, handler in handlers.items():
            signal.signal(number, handler)


def _end(number: int, _: object) -> None:
    sys.exit(128 + number)
