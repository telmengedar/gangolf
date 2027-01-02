"""Playing a sound on one output."""

import json
import subprocess
from collections.abc import Callable, Iterable
from queue import SimpleQueue
from threading import Thread
from typing import BinaryIO

import numpy

from gangolf_audio.audio import FULL_SCALE

PROPERTIES = json.dumps(
    {"application.name": "gangolf-audio", "node.dont-reconnect": True, "state.restore-target": False}
)


def play(output: str, rate: int, pieces: Iterable[numpy.ndarray], started: Callable[[], None]) -> bool:
    """Play mono pieces as they come on this output and no other, and return whether it took all of them."""
    process = _open(output, rate)
    queue = SimpleQueue()
    thread = Thread(target=_feed, args=(process.stdin, queue), daemon=True)
    thread.start()
    try:
        for number, piece in enumerate(pieces):
            queue.put(numpy.clip(piece * FULL_SCALE, -FULL_SCALE, FULL_SCALE - 1).astype("<i2").tobytes())
            if number == 0:
                started()
        queue.put(None)
        thread.join()
        return process.wait() == 0
    finally:
        process.kill()
        queue.put(None)
        process.wait()


def _open(output: str, rate: int) -> subprocess.Popen:
    return subprocess.Popen(
        [
            "pw-play",
            f"--target={output}",
            f"--properties={PROPERTIES}",
            "--media-role=gangolf-audio",
            f"--rate={rate}",
            "--channels=1",
            "--format=s16",
            "-",
        ],
        stdin=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )


def _feed(stream: BinaryIO, queue: SimpleQueue) -> None:
    try:
        with stream:
            for frames in iter(queue.get, None):
                stream.write(frames)
                stream.flush()
    except BrokenPipeError:
        pass
