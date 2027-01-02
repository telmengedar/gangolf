import sys
from pathlib import Path

import pytest

from gangolf_audio import cli
from gangolf_audio.api_keys import ApiKeys
from servers import message_server

API_KEY = "KEYID.SECRET"


def run(monkeypatch: pytest.MonkeyPatch, home: Path, *arguments: str) -> None:
    monkeypatch.setenv("HOME", str(home))
    monkeypatch.setattr(sys, "argv", ["gangolf-audio", *arguments])
    cli.main()


def test_main_when_login_is_given_stores_the_key_and_does_not_show_it(
    monkeypatch: pytest.MonkeyPatch, capfd: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    prompts: list[str] = []
    monkeypatch.setattr(cli, "getpass", lambda prompt: prompts.append(prompt) or f" {API_KEY}\n")

    run(monkeypatch, tmp_path, "login", "Selene")

    folder = tmp_path / ".config" / "gangolf-audio"
    assert prompts == ["API key for Selene: "]
    assert ApiKeys(folder / "api-keys.json").read("Selene") == API_KEY
    assert API_KEY not in (folder / "config.toml").read_text()
    shown = capfd.readouterr()
    assert shown.out.endswith("API key for Selene stored\n")
    assert API_KEY not in shown.out + shown.err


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
