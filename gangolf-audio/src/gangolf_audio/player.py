"""Playing one sound on several outputs at once."""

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


def play(outputs: list[str], rate: int, pieces: Iterable[numpy.ndarray], started: Callable[[], None]) -> list[str]:
    """Play mono pieces as they come, and return the outputs that did not take all of them."""
    processes, queues, threads = [], [], []
    try:
        for output in outputs:
            processes.append(_open(output, rate))
            queues.append(SimpleQueue())
            threads.append(Thread(target=_feed, args=(processes[-1].stdin, queues[-1]), daemon=True))
            threads[-1].start()
        for number, piece in enumerate(pieces):
            frames = numpy.clip(piece * FULL_SCALE, -FULL_SCALE, FULL_SCALE - 1).astype("<i2").tobytes()
            for queue in queues:
                queue.put(frames)
            if number == 0:
                started()
        for queue in queues:
            queue.put(None)
        for thread in threads:
            thread.join()
        return [output for output, process in zip(outputs, processes) if process.wait() != 0]
    finally:
        for process, queue in zip(processes, queues):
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
