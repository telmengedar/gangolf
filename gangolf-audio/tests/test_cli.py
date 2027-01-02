import os
import signal
import subprocess
import sys
import time
from collections.abc import Callable
from pathlib import Path
from types import SimpleNamespace

import numpy
import pytest
from transcribe_cpp import TranscribeError

from gangolf_audio import cli
from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.audio import write_wav
from gangolf_audio.config import load_configuration
from gangolf_audio.engine import Engine
from gangolf_audio.models import MODELS, SPEECH_CHECK
from pipewire import EFFECT, RAW, install, laptop, source
from servers import Answer, message_server
from terminal import PROGRAM, run_on_terminal

API_KEY = "KEYID.SECRET"


NO_SERVER = "http://127.0.0.1:1/api"


def run(monkeypatch: pytest.MonkeyPatch, home: Path, *arguments: str) -> None:
    monkeypatch.setenv("HOME", str(home))
    monkeypatch.setattr(sys, "argv", ["gangolf-audio", *arguments])
    cli.main()


def write_settings(home: Path, selene: str, gangolf: str) -> ApiKeys:
    """Write settings with both targets, and return their API keys."""
    folder = home / ".config" / "gangolf-audio"
    folder.mkdir(parents=True)
    (folder / "config.toml").write_text(
        f'[[targets]]\nname = "Selene"\nkey = "F8"\nkind = "divoid"\naddress = "{selene}"\nrecipient = 7\n'
        f'subject = "[pooshit] voice"\n'
        f'[[targets]]\nname = "Gangolf"\nkey = "F9"\nkind = "gangolf"\naddress = "{gangolf}"\n'
    )
    return ApiKeys(folder / "api-keys.json")


def write_engine_settings(home: Path, model: str) -> None:
    """Write settings for the engine and empty model files."""
    folder = home / ".config" / "gangolf-audio"
    folder.mkdir(parents=True)
    (folder / "config.toml").write_text(f'model = "{model}"\nlanguage = "de"\nnames = ["Anna"]\n')
    models = home / ".local" / "share" / "gangolf-audio" / "models"
    models.mkdir(parents=True)
    for file in (SPEECH_CHECK, MODELS[model]):
        (models / file.name).touch()


def question(name: str) -> str:
    return f"API key for {name} (Enter alone changes nothing): "


def test_main_when_setup_is_given_checks_each_key_with_one_read_and_stores_both(tmp_path: Path) -> None:
    messages = {"result": [{"id": 1, "body": "text of the server"}], "total": 1}
    account = {"id": 1, "name": "text of the server", "permissions": ["host"]}

    with message_server(messages) as divoid, message_server(account) as gangolf:
        api_keys = write_settings(tmp_path, divoid.address, gangolf.address)
        session = run_on_terminal(
            tmp_path, ["setup"], [(question("Selene"), " SELENE.SECRET \n"), (question("Gangolf"), "GANGOLF.SECRET\n")]
        )

    requests = [*divoid.requests, *gangolf.requests]
    assert [(request.method, request.path, request.authorization, request.message) for request in requests] == [
        ("GET", "/api/messages?count=1", "Bearer SELENE.SECRET", None),
        ("GET", "/api/v3/users/current", "Bearer GANGOLF.SECRET", None),
    ]
    assert (api_keys.read("Selene"), api_keys.read("Gangolf")) == ("SELENE.SECRET", "GANGOLF.SECRET")
    assert session.shown.splitlines()[-6:] == [
        question("Selene"),
        "API key for Selene: asking the server",
        "API key for Selene stored, the server accepts it",
        question("Gangolf"),
        "API key for Gangolf: asking the server",
        "API key for Gangolf stored, the server accepts it",
    ]
    assert "SECRET" not in session.shown
    assert session.shows_input
    assert session.status == 0


@pytest.mark.parametrize(
    ("typed", "answers", "state", "stored"),
    [
        (API_KEY, [{"result": [], "total": 0}], "stored, the server accepts it", API_KEY),
        (API_KEY, [401], "REFUSED (HTTP 401), not stored", "OLD"),
        (API_KEY, [403], "REFUSED (HTTP 403), not stored", "OLD"),
        ("Bearer SECRET", [], "REFUSED (this is not an API key), not stored", "OLD"),
        ("SECRETé", [], "REFUSED (this is not an API key), not stored", "OLD"),
        ("", [], "unchanged", "OLD"),
        (API_KEY, [404], "stored, NOT CHECKED (HTTP 404)", API_KEY),
        (API_KEY, [200], "stored, NOT CHECKED (the server answered something else)", API_KEY),
        (API_KEY, [{"result": None}], "stored, NOT CHECKED (the server answered something else)", API_KEY),
        (API_KEY, [b""], "stored, NOT CHECKED (connection broke before the answer)", API_KEY),
    ],
)
def test_main_when_login_is_given_shows_what_became_of_the_key(
    typed: str, answers: list[Answer], state: str, stored: str, tmp_path: Path
) -> None:
    with message_server(*answers) as server:
        api_keys = write_settings(tmp_path, server.address, NO_SERVER)
        api_keys.store("Selene", "OLD")
        session = run_on_terminal(tmp_path, ["login", "Selene"], [(question("Selene"), f"{typed}\n")])

    assert [request.method for request in server.requests] == ["GET"] * len(answers)
    assert api_keys.read("Selene") == stored
    assert session.shown.splitlines()[-1] == f"API key for Selene {state}"
    assert "SECRET" not in session.shown
    assert "answer of the server" not in session.shown
    assert session.shows_input


@pytest.mark.parametrize(
    ("account", "state", "stored"),
    [
        ({"permissions": ["admin"]}, "stored, the server accepts it", API_KEY),
        ({"permissions": ["read"]}, "REFUSED (it may not send messages), not stored", "OLD"),
        ({"permissions": None}, "stored, NOT CHECKED (the server answered something else)", API_KEY),
    ],
)
def test_main_when_login_of_gangolf_is_given_judges_the_permissions(
    account: dict, state: str, stored: str, tmp_path: Path
) -> None:
    with message_server(account) as server:
        api_keys = write_settings(tmp_path, NO_SERVER, server.address)
        api_keys.store("Gangolf", "OLD")
        session = run_on_terminal(tmp_path, ["login", "Gangolf"], [(question("Gangolf"), f"{API_KEY}\n")])

    assert [request.path for request in server.requests] == ["/api/v3/users/current"]
    assert api_keys.read("Gangolf") == stored
    assert session.shown.splitlines()[-1] == f"API key for Gangolf {state}"


def test_main_when_the_first_key_fails_in_setup_still_asks_for_the_second(tmp_path: Path) -> None:
    api_keys = write_settings(tmp_path, NO_SERVER, NO_SERVER)

    session = run_on_terminal(
        tmp_path, ["setup"], [(question("Selene"), "no key\n"), (question("Gangolf"), f"{API_KEY}\n")]
    )

    assert "API key for Selene REFUSED (this is not an API key), not stored" in session.shown.splitlines()
    assert session.shown.splitlines()[-1] == "API key for Gangolf stored, NOT CHECKED (server not reached)"
    assert (api_keys.read("Selene"), api_keys.read("Gangolf")) == (None, API_KEY)


@pytest.mark.parametrize("command", [["setup"], ["login", "Gangolf"]])
def test_main_when_a_key_is_pasted_during_a_check_neither_shows_it_nor_leaves_it_for_the_shell(
    command: list[str], tmp_path: Path
) -> None:
    def slow() -> dict:
        time.sleep(1)
        return {"result": [], "permissions": ["host"]}

    steps = [
        step
        for name in ("Selene", "Gangolf")
        if name in command or command == ["setup"]
        for step in ((question(name), f"{API_KEY}\n"), (f"{name}: asking the server", "PASTED.SECRET\n"))
    ]
    with message_server(slow) as divoid, message_server(slow) as gangolf:
        write_settings(tmp_path, divoid.address, gangolf.address)
        session = run_on_terminal(tmp_path, command, steps)

    assert session.shown.splitlines()[-1] == "API key for Gangolf stored, the server accepts it"
    assert "SECRET" not in session.shown
    assert session.unread == 0
    assert session.shows_input


@pytest.mark.parametrize("cue", ["changes nothing): ", "asking the server"])
@pytest.mark.parametrize(
    ("ending", "status"),
    [("\x03", 0), (signal.SIGTERM, 143), (signal.SIGHUP, 129), (signal.SIGQUIT, 131)],
)
def test_main_when_login_is_interrupted_leaves_the_terminal_as_it_was(
    cue: str, ending: str | signal.Signals, status: int, tmp_path: Path
) -> None:
    def slow() -> int:
        time.sleep(2)
        return 200

    steps: list[tuple[str, str | signal.Signals]] = [(cue, ending)]
    if cue == "asking the server":
        steps.insert(0, (question("Selene"), f"{API_KEY}\n"))
    with message_server(slow) as server:
        api_keys = write_settings(tmp_path, server.address, NO_SERVER)
        session = run_on_terminal(tmp_path, ["login", "Selene"], steps)

    assert api_keys.read("Selene") is None
    assert "SECRET" not in session.shown
    assert session.shows_input
    assert session.status == status


def test_main_when_the_key_file_is_damaged_leaves_the_terminal_as_it_was(tmp_path: Path) -> None:
    write_settings(tmp_path, NO_SERVER, NO_SERVER)
    path = tmp_path / ".config" / "gangolf-audio" / "api-keys.json"
    path.write_text("SECRET")

    session = run_on_terminal(tmp_path, ["login", "Selene"], [(question("Selene"), f"{API_KEY}\n")])

    assert f"{path} is damaged" in session.shown
    assert "SECRET" not in session.shown
    assert session.shows_input
    assert session.status == 1


def test_main_when_there_is_no_terminal_does_not_read_a_key(tmp_path: Path) -> None:
    api_keys = write_settings(tmp_path, NO_SERVER, NO_SERVER)

    ended = subprocess.run(
        [sys.executable, "-c", PROGRAM, "setup"],
        input=f"{API_KEY}\n",
        env=os.environ | {"HOME": str(tmp_path)},
        start_new_session=True,
        capture_output=True,
        text=True,
    )

    assert ended.returncode == 1
    assert ended.stderr.endswith("gangolf-audio: there is no terminal that can hide what you type\n")
    assert "API key for" not in ended.stdout + ended.stderr
    assert api_keys.read("Selene") is None


def test_main_when_login_names_no_target_lists_them(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    with pytest.raises(SystemExit, match="the settings have no target Toni, there are: Selene, Gangolf"):
        run(monkeypatch, tmp_path, "login", "Toni")


def test_main_when_resend_is_given_sends_the_unsent_lines(
    monkeypatch: pytest.MonkeyPatch, capfd: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    folder = tmp_path / ".config" / "gangolf-audio"
    unsent = tmp_path / ".local" / "share" / "gangolf-audio" / "unsent"
    folder.mkdir(parents=True)
    unsent.mkdir(parents=True)
    (unsent / "1.json").write_text('{"target": "Gangolf", "text": "Hello"}')
    (unsent / "2.json").write_text('{"target": "Gangolf", "text": "World"}')
    ApiKeys(folder / "api-keys.json").store("Gangolf", API_KEY)

    with message_server(201, 401) as server:
        (folder / "config.toml").write_text(
            f'[[targets]]\nname = "Gangolf"\nkey = "F9"\nkind = "gangolf"\naddress = "{server.address}"\n'
        )
        run(monkeypatch, tmp_path, "resend")

    assert len(server.requests) == 2
    shown = capfd.readouterr()
    assert shown.out.splitlines()[1:] == [
        "resending → Gangolf: Hello",
        "Gangolf: sent",
        "resending → Gangolf: World",
        "Gangolf: NOT SENT (HTTP 401)",
        "Unsent lines: 1. Send them with: uv run --project gangolf-audio gangolf-audio resend",
    ]
    assert API_KEY not in shown.out + shown.err


@pytest.mark.parametrize(("model", "hints"), [("cohere-transcribe-2.0", []), ("whisper-large-v3-turbo", ["Anna"])])
def test_main_when_measure_is_given_measures_the_configured_model(
    model: str, hints: list[str], monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_engine_settings(tmp_path, model)
    calls = []
    monkeypatch.setattr(cli, "measure", lambda *arguments: calls.append(arguments[:5]))

    run(monkeypatch, tmp_path, "measure")

    data = tmp_path / ".local" / "share" / "gangolf-audio"
    speech_check, speech_model = (data / "models" / file.name for file in (SPEECH_CHECK, MODELS[model]))
    assert calls == [(speech_check, speech_model, hints, "de", data / "measurement.txt")]
    assert f"Measurement: {data / 'measurement.txt'}\n" in capsys.readouterr().out


@pytest.mark.parametrize(("model", "hints"), [("cohere-transcribe-2.0", []), ("whisper-large-v3-turbo", ["Anna"])])
def test_main_when_a_model_is_loaded_prepares_it_with_the_settings_and_says_that_it_may_take_time(
    model: str, hints: list[str], monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_engine_settings(tmp_path, model)
    (tmp_path / "line.wav").touch()
    prepared = []

    def refuse(_: Path, __: Path, names: list[str], language: str, progress: Callable[[int, int], None]) -> None:
        progress(3, 7)
        prepared.append((names, language))
        raise TranscribeError("no engine in this test")

    monkeypatch.setattr(cli, "load_engine", refuse)

    with pytest.raises(SystemExit, match="no engine in this test"):
        run(monkeypatch, tmp_path, "transcribe", str(tmp_path))

    assert prepared == [(hints, "de")]
    shown = capsys.readouterr().out
    assert f"Loading {model}. The first start" in shown
    assert "\nPrepared 3 of 7\n" in shown


def test_main_when_compare_is_given_runs_all_models_and_corrects_names_only_for_cohere(
    monkeypatch: pytest.MonkeyPatch, capfd: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    data = tmp_path / ".local" / "share" / "gangolf-audio"
    write_wav(data / "recordings" / "1.wav", numpy.zeros(16_000, numpy.float32))
    (data / "reference.txt").write_text("Gangolf opens DiVoid now")
    (data / "models").mkdir()
    for file in (SPEECH_CHECK, *MODELS.values()):
        (data / "models" / file.name).touch()

    def load_engine(speech_check: Path, model: Path, names: list[str], language: str, _: object) -> Engine:
        check = SimpleNamespace(run=lambda *_, **__: SimpleNamespace(segments=("speech",)))
        session = SimpleNamespace(run=lambda *_, **__: SimpleNamespace(text="Gangolf opens Devoid now", language="en"))
        return Engine(check, session, f"a card with {model.name}")

    monkeypatch.setattr(cli, "load_engine", load_engine)
    run(monkeypatch, tmp_path, "compare")

    report = (data / "comparison.txt").read_text()
    for model, file in MODELS.items():
        wrong, text = ("1", "Gangolf opens Devoid now") if file.takes_names else ("0", "Gangolf opens DiVoid now")
        assert f"{model}: setup unclear {wrong} of 4 words wrong" in report
        assert f"\n{model}: {text}\n" in report
        assert f"  on a card with {file.name}\n" in report
    assert capfd.readouterr().out.splitlines()[-1] == f"Comparison, to paste or send: {data / 'comparison.txt'}"


@pytest.mark.parametrize(
    ("model", "names", "vocabularies", "text"),
    [
        ("cohere-transcribe-2.0", '["Gangolf", "DiVoid"]', [[]], "Gangolf opens DiVoid"),
        ("cohere-transcribe-2.0", '["Gangolf"]', [[]], "Gangolf opens Devoid"),
        ("qwen3-asr-1.7b", '["Gangolf", "DiVoid"]', [["Gangolf", "DiVoid"], []], "Gangolf opens Devoid"),
    ],
)
def test_main_when_transcribe_is_given_corrects_names_only_for_a_model_that_takes_none(
    model: str, names: str, vocabularies: list[list[str]], text: str, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    models = tmp_path / ".local" / "share" / "gangolf-audio" / "models"
    settings = tmp_path / ".config" / "gangolf-audio" / "config.toml"
    for folder in (models, settings.parent):
        folder.mkdir(parents=True)
    for file in (SPEECH_CHECK, MODELS[model]):
        (models / file.name).touch()
    settings.write_text(f'model = "{model}"\nnames = {names}\n')
    write_wav(tmp_path / "recordings" / "1.wav", numpy.zeros(16_000, numpy.float32))
    given = []

    def recognise(_: numpy.ndarray, vocabulary: list[str]) -> SimpleNamespace:
        given.append(vocabulary)
        return SimpleNamespace(text="Gangolf opens Devoid", language="en")

    def load_engine(speech_check: Path, model: Path, hints: list[str], language: str, _: object) -> Engine:
        check = SimpleNamespace(run=lambda *_, **__: SimpleNamespace(segments=("speech",)))
        return Engine(check, SimpleNamespace(run=recognise), "a card")

    monkeypatch.setattr(cli, "load_engine", load_engine)
    run(monkeypatch, tmp_path, "transcribe", str(tmp_path / "recordings"))

    assert given == vocabularies
    table = (tmp_path / "recordings" / f"transcripts-{model}.csv").read_text()
    assert table.splitlines()[1].startswith(f"1.wav,{text},")


MICROPHONE_QUESTION = "Number of the microphone (Enter alone changes nothing): "


@pytest.mark.parametrize(
    ("typed", "last_line", "stored", "status"),
    [
        ("2", "Microphone stored: SC450USB Mono. The next start uses it", "SC450USB Mono", 0),
        ("", MICROPHONE_QUESTION, "", 0),
        ("4", "gangolf-audio: 4 is not a number of this list, nothing was changed", "", 1),
    ],
)
def test_main_when_microphone_is_given_lists_the_names_and_stores_the_choice(
    typed: str, last_line: str, stored: str, status: int, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, laptop(EFFECT))

    session = run_on_terminal(tmp_path, ["microphone"], [(MICROPHONE_QUESTION, f"{typed}\n")])

    lines = session.shown.splitlines()
    first = lines.index("1  Built-in Audio Analog Stereo")
    assert lines[first:first + 3] == [
        "1  Built-in Audio Analog Stereo",
        "2  SC450USB Mono",
        "3  SC450USB Voice Effects (effect or virtual, no microphone)",
    ]
    assert lines[-1].endswith(last_line)
    assert session.status == status
    assert load_configuration(tmp_path / ".config" / "gangolf-audio" / "config.toml").microphone == stored


def test_main_when_two_microphones_have_one_description_stores_the_unique_name(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    install(monkeypatch, tmp_path, [source(name, "Desk", **{"device.id": 50}) for name in (RAW, "other")])

    run_on_terminal(tmp_path, ["microphone"], [(MICROPHONE_QUESTION, "1\n")])

    assert load_configuration(tmp_path / ".config" / "gangolf-audio" / "config.toml").microphone == RAW
