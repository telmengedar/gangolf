import json
import resource
import socket
import threading
from concurrent.futures import ThreadPoolExecutor, wait
from pathlib import Path

import pytest

from gangolf_audio import sender as sender_module
from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.config import Target
from gangolf_audio.display import Display
from gangolf_audio.sender import Sender
from servers import Answer, MessageServer, message_server

API_KEY = "KEYID.SECRET"


def gangolf(server: MessageServer) -> Target:
    return Target("Gangolf", "F9", "gangolf", server.address)


def selene(server: MessageServer) -> Target:
    return Target("Selene", "F8", "divoid", server.address, 2, "[teams] voice")


def sender(folder: Path) -> Sender:
    api_keys = ApiKeys(folder / "api-keys.json")
    api_keys.store("Gangolf", API_KEY)
    api_keys.store("Selene", API_KEY)
    return Sender(api_keys, folder / "unsent", Display())


def unsent(folder: Path) -> list[dict]:
    return [json.loads(path.read_text()) for path in sorted((folder / "unsent").iterdir())]


def test_send_when_the_target_is_gangolf_posts_one_local_line(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    with message_server(201) as server:
        sender(tmp_path).send(gangolf(server), "Grüß dich")

    [request] = server.requests
    assert request.path == "/api/v3/messages"
    assert request.authorization == f"Bearer {API_KEY}"
    assert request.content_type == "application/json"
    assert request.message == {
        "service": "localhost",
        "channel": "host",
        "user": {"service": "localhost", "serviceId": "host", "name": "Rugenforth"},
        "chunks": [{"type": "text", "data": "Grüß dich"}],
    }
    assert capsys.readouterr().out == "Gangolf: sent\n"
    assert unsent(tmp_path) == []


def test_send_when_the_target_is_a_divoid_user_posts_one_message_with_the_note(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    with message_server(200) as server:
        sender(tmp_path).send(selene(server), "Open the task")

    [request] = server.requests
    assert request.path == "/api/messages"
    assert request.authorization == f"Bearer {API_KEY}"
    assert request.message == {
        "recipientId": 2,
        "subject": "[teams] voice",
        "body": "Open the task\n\n(Spoken on stream, may contain recognition errors.)",
    }
    assert capsys.readouterr().out == "Selene: sent\n"
    assert unsent(tmp_path) == []


@pytest.mark.parametrize(
    ("answer", "state"),
    [
        (302, "NOT SENT (HTTP 302)"),
        (401, "NOT SENT (HTTP 401)"),
        (500, "UNCLEAR, it may have arrived (HTTP 500)"),
        (503, "UNCLEAR, it may have arrived (HTTP 503)"),
        (b"text of the server\r\n\r\n", "UNCLEAR, it may have arrived (connection broke before the answer)"),
        (b"", "UNCLEAR, it may have arrived (connection broke before the answer)"),
    ],
)
def test_send_when_it_is_not_confirmed_shows_the_state_and_keeps_the_line(
    answer: Answer, state: str, tmp_path: Path, capfd: pytest.CaptureFixture[str]
) -> None:
    with message_server(answer) as server:
        sender(tmp_path).send(gangolf(server), "Hello")

    assert len(server.requests) == 1
    shown = capfd.readouterr()
    assert shown.out == f"Gangolf: {state}\n"
    assert shown.err == ""
    assert unsent(tmp_path) == [{"target": "Gangolf", "text": "Hello"}]


def test_send_when_the_server_does_not_answer_in_time_is_unclear(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr(sender_module, "ANSWER_SECONDS", 0.2)
    with socket.create_server(("127.0.0.1", 0)) as listener:
        address = f"http://127.0.0.1:{listener.getsockname()[1]}/api"
        sender(tmp_path).send(Target("Gangolf", "F9", "gangolf", address), "Hello")

    assert capsys.readouterr().out == (
        "Gangolf: UNCLEAR, it may have arrived (connection broke before the answer)\n"
    )
    assert len(unsent(tmp_path)) == 1


def test_send_when_the_server_is_not_reached_keeps_the_line(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    with message_server() as server:
        target = gangolf(server)

    sender(tmp_path).send(target, "Hello")

    assert capsys.readouterr().out == "Gangolf: NOT SENT (server not reached)\n"
    assert unsent(tmp_path) == [{"target": "Gangolf", "text": "Hello"}]


def test_send_when_the_address_is_https_does_not_send_the_key_in_plain_text(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    received: list[bytes] = []

    with socket.create_server(("127.0.0.1", 0)) as listener:

        def answer() -> None:
            connection, _ = listener.accept()
            with connection:
                received.append(connection.recv(65_536))

        thread = threading.Thread(target=answer)
        thread.start()
        address = f"https://127.0.0.1:{listener.getsockname()[1]}/api"
        sender(tmp_path).send(Target("Selene", "F8", "divoid", address, 2, "voice"), "Hello")
        thread.join()

    tls_handshake = 0x16
    assert received[0][0] == tls_handshake
    assert API_KEY.encode() not in received[0]
    assert capsys.readouterr().out == "Selene: NOT SENT (server not reached)\n"


def test_send_when_no_key_is_stored_makes_no_request(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    with message_server() as server:
        Sender(ApiKeys(tmp_path / "api-keys.json"), tmp_path / "unsent", Display()).send(gangolf(server), "Hello")

    assert server.requests == []
    assert capsys.readouterr().out == "Gangolf: NOT SENT (no API key)\n"
    assert unsent(tmp_path) == [{"target": "Gangolf", "text": "Hello"}]


def test_send_when_the_request_arrives_has_the_line_on_disk(tmp_path: Path) -> None:
    on_disk: list[list[dict]] = []

    def look() -> int:
        on_disk.append(unsent(tmp_path))
        return 201

    with message_server(look) as server:
        sender(tmp_path).send(gangolf(server), "Hello")

    assert on_disk == [[{"target": "Gangolf", "text": "Hello"}]]
    assert unsent(tmp_path) == []


def test_send_when_the_line_cannot_be_written_whole_leaves_no_damaged_line(tmp_path: Path) -> None:
    with message_server() as server:
        sending = sender(tmp_path)
        limits = resource.getrlimit(resource.RLIMIT_FSIZE)
        resource.setrlimit(resource.RLIMIT_FSIZE, (10, limits[1]))
        try:
            with pytest.raises(OSError, match="File too large"):
                sending.send(gangolf(server), "Hello")
        finally:
            resource.setrlimit(resource.RLIMIT_FSIZE, limits)

    assert server.requests == []
    assert sending.waiting() == []


def test_resend_when_lines_wait_sends_each_once_in_order_and_keeps_the_refused(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    with message_server(503, 401, b"", 201, 400, 201) as server:
        target = gangolf(server)
        for text in ("one", "two", "three"):
            sender(tmp_path).send(target, text)
        capsys.readouterr()

        sender(tmp_path).resend([target])

    texts = [request.message["chunks"][0]["data"] for request in server.requests]
    assert texts == ["one", "two", "three", "one", "two", "three"]
    assert capsys.readouterr().out.splitlines() == [
        "resending → Gangolf: one",
        "Gangolf: sent",
        "resending → Gangolf: two",
        "Gangolf: NOT SENT (HTTP 400)",
        "resending → Gangolf: three",
        "Gangolf: sent",
    ]
    assert unsent(tmp_path) == [{"target": "Gangolf", "text": "two"}]
    assert len(sender(tmp_path).waiting()) == 1


def test_resend_when_the_target_left_the_settings_keeps_the_line(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    with message_server(401) as server:
        sender(tmp_path).send(gangolf(server), "Hello")

        sender(tmp_path).resend([selene(server)])

    assert len(server.requests) == 1
    assert capsys.readouterr().out.splitlines()[1:] == [
        "resending → Gangolf: Hello",
        "Gangolf: NOT SENT (no such target in the settings)",
    ]
    assert unsent(tmp_path) == [{"target": "Gangolf", "text": "Hello"}]


def test_resend_when_a_line_is_damaged_names_it_and_sends_the_others(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    sending = sender(tmp_path)
    folder = tmp_path / "unsent"
    folder.mkdir()
    for name, content in (("1", ""), ("2", "[]"), ("3", '{"target": [], "text": "x"}')):
        (folder / f"{name}.json").write_text(content)
    (folder / "4.json").write_text('{"target": "Gangolf", "text": "Hello"}')

    with message_server(201) as server:
        sending.resend([gangolf(server)])

    assert capsys.readouterr().out.splitlines() == [
        *(f"{name}.json: FAILED, {folder / name}.json is damaged, delete it" for name in "123"),
        "resending → Gangolf: Hello",
        "Gangolf: sent",
    ]
    assert [path.name for path in sending.waiting()] == ["1.json", "2.json", "3.json"]


@pytest.mark.parametrize(
    ("status", "state"),
    [
        (201, "sent"),
        (401, "NOT SENT (HTTP 401)"),
        (503, "UNCLEAR, it may have arrived (HTTP 503)"),
    ],
)
def test_resend_when_a_file_is_deleted_while_its_line_is_sent_shows_the_state_and_goes_on(
    status: int, state: str, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    sending = sender(tmp_path)
    folder = tmp_path / "unsent"
    folder.mkdir()
    for name, text in (("1", "one"), ("2", "two")):
        (folder / f"{name}.json").write_text(json.dumps({"target": "Gangolf", "text": text}))

    def delete() -> int:
        (folder / "1.json").unlink()
        return status

    with message_server(delete, 201) as server:
        sending.resend([gangolf(server)])

    assert capsys.readouterr().out.splitlines() == [
        "resending → Gangolf: one",
        f"Gangolf: {state}",
        "resending → Gangolf: two",
        "Gangolf: sent",
    ]
    assert sending.waiting() == []


class HeldAnswer:
    """An answer that the server gives when the test allows it."""

    def __init__(self, status: int | None) -> None:
        self.asked = threading.Event()
        self.allowed = threading.Event()
        self._status = status

    def __call__(self) -> int:
        self.asked.set()
        assert self.allowed.wait(10)
        if self._status is None:
            raise ConnectionAbortedError
        return self._status


@pytest.mark.parametrize("first", ["send", "resend"])
@pytest.mark.parametrize(("status", "kept"), [(201, []), (503, ["Hello"]), (401, ["Hello"]), (None, ["Hello"])])
def test_resend_when_a_line_is_being_sent_does_not_send_it_again(
    first: str, status: int | None, kept: list[str], tmp_path: Path
) -> None:
    held = HeldAnswer(status)
    folder = tmp_path / "unsent"
    folder.mkdir()
    (folder / "9.json").write_text('{"target": "Gangolf", "text": "later line"}')
    with message_server(held, 201) as server, ThreadPoolExecutor(2) as threads:
        target = gangolf(server)
        if first == "send":
            sending = threads.submit(sender(tmp_path).send, target, "Hello")
        else:
            (folder / "1.json").write_text('{"target": "Gangolf", "text": "Hello"}')
            sending = threads.submit(sender(tmp_path).resend, [target])
        assert held.asked.wait(10)
        resending = threads.submit(sender(tmp_path).resend, [target])
        wait([resending], 0.5)
        overlapped = len(server.requests) > 1 or resending.done()
        held.allowed.set()
        sending.result(10)
        resending.result(10)

    assert not overlapped
    assert [request.message["chunks"][0]["data"] for request in server.requests] == ["Hello", "later line"]
    assert [line["text"] for line in unsent(tmp_path)] == kept
