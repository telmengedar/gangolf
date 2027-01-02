"""Which recording is which point of a text that was read twice."""

from dataclasses import dataclass
from itertools import groupby

from gangolf_audio.words import count_errors

SETUPS = ("effect chain", "raw microphone")
UNCLEAR = "setup unclear"
LARGEST_ERROR_SHARE = 0.6


@dataclass(frozen=True)
class Match:
    """What a recording was taken for. The point is its index, or None if the recording fits no point."""

    recording: str
    point: int | None
    setup: str
    counted: bool


def match_recordings(points: list[list[str]], heard: dict[str, list[list[str]]]) -> list[Match]:
    """Match recordings in time order, each with the words of the models that could process it, to points and setups."""
    closest = {recording: _closest_point(points, versions) for recording, versions in heard.items()}
    found = [recording for recording, point in closest.items() if point is not None]
    second = _start_of_second_reading([closest[recording] for recording in found], len(points))
    if second is None:
        setups = dict.fromkeys(found, UNCLEAR)
        counted = set(found)
    else:
        setups = {recording: SETUPS[place >= second] for place, recording in enumerate(found)}
        counted = set({(closest[recording], setups[recording]): recording for recording in found}.values())
    return [
        Match(recording, point, setups.get(recording, ""), recording in counted)
        for recording, point in closest.items()
    ]


def _closest_point(points: list[list[str]], versions: list[list[str]]) -> int | None:
    shares = [
        (count_errors(words, version) / len(words), point)
        for point, words in enumerate(points)
        for version in versions
    ]
    share, point = min(shares, default=(1, None))
    return point if share <= LARGEST_ERROR_SHARE else None


def _start_of_second_reading(read: list[int], points: int) -> int | None:
    if [point for point, _ in groupby(read)] != [*range(points)] * 2:
        return None
    return next(place for place in range(1, len(read)) if read[place] < read[place - 1])
