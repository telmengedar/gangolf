"""Which recording is which point of a text that was read twice."""

from dataclasses import dataclass

from gangolf_audio.words import count_errors

SETUPS = ("effect chain", "raw microphone")
LARGEST_ERROR_SHARE = 0.6


@dataclass(frozen=True)
class Match:
    """What a recording was taken for. The point is its index, or None if the recording fits no point."""

    recording: str
    point: int | None
    setup: str
    counted: bool


def match_recordings(points: list[list[str]], heard: dict[str, list[list[str]]]) -> list[Match]:
    """Match recordings in time order, each with the words every model heard, to the points and the two setups."""
    closest = {recording: _closest_point(points, versions) for recording, versions in heard.items()}
    found = [recording for recording, point in closest.items() if point is not None]
    second_pass = found[_first_pass_length([closest[recording] for recording in found]):]
    setups = {recording: SETUPS[recording in second_pass] for recording in found}
    last = {(closest[recording], setups[recording]): recording for recording in found}
    return [
        Match(recording, point, setups.get(recording, ""), recording in last.values())
        for recording, point in closest.items()
    ]


def _closest_point(points: list[list[str]], versions: list[list[str]]) -> int | None:
    share, point = min(
        (count_errors(words, version) / len(words), point)
        for point, words in enumerate(points)
        for version in versions
    )
    return point if share <= LARGEST_ERROR_SHARE else None


def _first_pass_length(points: list[int]) -> int:
    return max(
        range(len(points) + 1),
        key=lambda length: (len(set(points[:length])) + len(set(points[length:])), length),
    )
