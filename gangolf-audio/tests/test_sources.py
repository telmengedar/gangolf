from pathlib import Path

import pytest

from gangolf_audio.errors import ToolError
from gangolf_audio.sources import find_source, list_sources
from pipewire import BUILT_IN, EFFECT, RAW, install, laptop, source


def test_list_sources_when_there_is_an_effect_chain_puts_it_last_and_marks_it(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, laptop(EFFECT))

    assert [item.label for item in list_sources()] == [
        "Built-in Audio Analog Stereo",
        "SC450USB Mono",
        "SC450USB Voice Effects (effect or virtual, no microphone)",
    ]


@pytest.mark.parametrize(
    ("wanted", "name"),
    [
        ("SC450USB: USB Audio (hw:2,0)", RAW),
        ("HDA Intel PCH: ALC256 Analog (hw:0,0)", BUILT_IN),
        ("SC450USB Mono", RAW),
        ("sc450", RAW),
        (RAW, RAW),
        ("SC450USB Voice Effects", EFFECT),
    ],
)
def test_find_source_when_the_name_fits_returns_it(
    wanted: str, name: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, laptop(BUILT_IN))

    assert find_source(wanted).name == name


def test_find_source_when_an_effect_has_the_same_description_returns_the_microphone(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, [source(EFFECT, "Desk"), source(RAW, "Desk", **{"device.id": 50})])

    assert find_source("Desk").name == RAW


@pytest.mark.parametrize("wanted", ["", "pipewire", "default"])
@pytest.mark.parametrize(
    ("objects", "label"),
    [
        (laptop(RAW), "SC450USB Mono"),
        (laptop(EFFECT), "SC450USB Voice Effects (effect or virtual, no microphone)"),
        (laptop("unlisted"), "default input of the system"),
        ([], "default input of the system"),
    ],
)
def test_find_source_when_the_system_default_is_wanted_names_it_whatever_it_is(
    wanted: str, objects: list[dict], label: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, objects)

    assert find_source(wanted).label == label


@pytest.mark.parametrize("wanted", ["SC450USB", "SC450USB: USB Audio (hw:2,0)", "SC450USB Mono"])
def test_find_source_when_only_the_effect_chain_is_left_does_not_take_it(
    wanted: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, [item for item in laptop(EFFECT) if RAW not in str(item)])

    with pytest.raises(ToolError, match="no connected microphone .* There are: Built-in Audio Analog Stereo. Choose"):
        find_source(wanted)


def test_find_source_when_there_is_no_microphone_says_none(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    install(monkeypatch, tmp_path, [])

    with pytest.raises(ToolError, match="no connected microphone has the name 'Desk'. There are: none. Choose"):
        find_source("Desk")


def test_find_source_when_two_microphones_fit_lists_them(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    desks = [source(name, name, **{"device.id": 50}) for name in ("Desk left", "Desk right")]
    install(monkeypatch, tmp_path, desks)

    with pytest.raises(ToolError, match="'desk' fits more than one microphone. There are: Desk left, Desk right."):
        find_source("desk")


def test_list_sources_when_pipewire_is_missing_says_so(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.setenv("PATH", str(tmp_path))

    with pytest.raises(ToolError, match="PipeWire is missing"):
        list_sources()


def test_list_sources_when_pipewire_does_not_run_says_so(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    install(monkeypatch, tmp_path, [])
    program = tmp_path / "programs" / "pw-dump"
    program.write_text("#!/bin/sh\nexit 1\n")

    with pytest.raises(ToolError, match="PipeWire, the sound system, does not answer"):
        list_sources()


@pytest.mark.parametrize("media_class", ["Audio/Sink", "Audio/Sink/Virtual"])
def test_find_source_when_the_default_input_is_an_output_refuses_it(
    media_class: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    objects = laptop("speakers")
    next(item for item in objects if item.get("info") and item["info"]["props"]["node.name"] == "speakers")[
        "info"
    ]["props"]["media.class"] = media_class
    install(monkeypatch, tmp_path, objects)

    with pytest.raises(ToolError, match="the default input of the system is the output speakers"):
        find_source("")
