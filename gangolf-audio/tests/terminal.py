import fcntl
import os
import pty
import select
import signal
import struct
import subprocess
import sys
import termios
import time
from dataclasses import dataclass
from pathlib import Path

PROGRAM = "from gangolf_audio.cli import main; main()"
LOCAL_MODES = 3


@dataclass(frozen=True)
class Session:
    """What a terminal showed, and its state after the program."""

    shown: str
    shows_input: bool
    unread: int
    status: int


def run_on_terminal(home: Path, arguments: list[str], steps: list[tuple[str, str | signal.Signals]]) -> Session:
    """Run the program on a pseudo terminal, and type each text, or send each signal, once its cue is shown."""
    master, slave = pty.openpty()
    try:
        process = subprocess.Popen(
            [sys.executable, "-c", PROGRAM, *arguments],
            stdin=slave,
            stdout=slave,
            stderr=slave,
            env=os.environ | {"HOME": str(home)},
            start_new_session=True,
            preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0),
        )
        shown = b""
        position = 0
        remaining = list(steps)
        deadline = time.monotonic() + 30
        while process.poll() is None or select.select([master], [], [], 0)[0]:
            if time.monotonic() > deadline:
                process.kill()
                raise TimeoutError(shown.decode())
            if select.select([master], [], [], 0.05)[0]:
                shown += os.read(master, 4096)
            if remaining and (found := shown.find(remaining[0][0].encode(), position)) >= 0:
                cue, action = remaining.pop(0)
                position = found + len(cue.encode())
                if isinstance(action, signal.Signals):
                    process.send_signal(action)
                else:
                    os.write(master, action.encode())
        assert remaining == []
        unread = struct.unpack("i", fcntl.ioctl(slave, termios.FIONREAD, b"\0" * 4))[0]
        shows_input = bool(termios.tcgetattr(slave)[LOCAL_MODES] & termios.ECHO)
        return Session(shown.decode().replace("\r\n", "\n"), shows_input, unread, process.returncode)
    finally:
        os.close(master)
        os.close(slave)
