import os
import shutil
import subprocess
from collections.abc import Iterator
from queue import Empty, SimpleQueue

import pytest
from Xlib import XK, X
from Xlib.display import Display
from Xlib.ext import xtest

from gangolf_audio.config import Target
from gangolf_audio.errors import ToolError
from gangolf_audio.x11_keys import X11Keys

SELENE = Target("Selene", "F8", "gangolf", "http://selene")
GANGOLF = Target("Gangolf", "F9", "gangolf", "http://gangolf")
pytestmark = pytest.mark.filterwarnings("ignore::pytest.PytestUnhandledThreadExceptionWarning")
needs_x_server = pytest.mark.skipif(shutil.which("Xvfb") is None, reason="Xvfb is not installed")


class Desktop:
    """A virtual desktop with a focused window of another program."""

    def __init__(self) -> None:
        self._display = Display()
        root = self._display.screen().root
        window = root.create_window(0, 0, 100, 100, 0, X.CopyFromParent, event_mask=X.KeyPressMask | X.KeyReleaseMask)
        window.map()
        self._display.sync()
        window.set_input_focus(X.RevertToParent, X.CurrentTime)
        self._display.sync()

    def press(self, key: str) -> None:
        self._send(X.KeyPress, key)

    def release(self, key: str) -> None:
        self._send(X.KeyRelease, key)

    def tap(self, key: str) -> None:
        self.press(key)
        self.release(key)

    def received(self) -> list[int]:
        self._display.sync()
        events = [self._display.next_event() for _ in range(self._display.pending_events())]
        return [event.detail for event in events if event.type == X.KeyPress]

    def key_code(self, key: str) -> int:
        return self._display.keysym_to_keycode(XK.string_to_keysym(key))

    def _send(self, kind: int, key: str) -> None:
        xtest.fake_input(self._display, kind, self.key_code(key))
        self._display.sync()


@pytest.fixture
def desktop(monkeypatch: pytest.MonkeyPatch) -> Iterator[Desktop]:
    reader, writer = os.pipe()
    command = ["Xvfb", "-displayfd", str(writer), "-screen", "0", "640x480x24", "-nolisten", "tcp"]
    server = subprocess.Popen(command, pass_fds=[writer], stderr=subprocess.DEVNULL)
    os.close(writer)
    with os.fdopen(reader) as number:
        monkeypatch.setenv("DISPLAY", f":{number.readline().strip()}")
    monkeypatch.delenv("WAYLAND_DISPLAY", raising=False)
    monkeypatch.delenv("XDG_SESSION_TYPE", raising=False)
    yield Desktop()
    server.terminate()
    server.wait()


def listen(targets: list[Target]) -> SimpleQueue:
    events: SimpleQueue = SimpleQueue()
    X11Keys(targets).listen(
        lambda target: events.put(("press", target.name)),
        lambda target: events.put(("release", target.name)),
    )
    return events


def take(events: SimpleQueue) -> list[tuple[str, str]]:
    taken = []
    while True:
        try:
            taken.append(events.get(timeout=0.3))
        except Empty:
            return taken


@needs_x_server
def test_listen_when_another_window_has_the_focus_reports_the_keys_and_keeps_them(desktop: Desktop) -> None:
    desktop.tap("F8")
    assert desktop.received() == [desktop.key_code("F8")]

    events = listen([SELENE, GANGOLF])
    desktop.tap("F8")
    desktop.tap("F9")
    desktop.tap("a")

    assert take(events) == [
        ("press", "Selene"),
        ("release", "Selene"),
        ("press", "Gangolf"),
        ("release", "Gangolf"),
    ]
    assert desktop.received() == [desktop.key_code("a")]


@needs_x_server
@pytest.mark.parametrize("locks", [["Caps_Lock"], ["Num_Lock"], ["Caps_Lock", "Num_Lock"]])
def test_listen_when_lock_keys_are_on_reports_the_keys(desktop: Desktop, locks: list[str]) -> None:
    for lock in locks:
        desktop.tap(lock)
    events = listen([SELENE])

    desktop.tap("F8")

    assert take(events) == [("press", "Selene"), ("release", "Selene")]


@needs_x_server
def test_listen_when_other_keys_are_typed_during_a_hold_does_not_report_them(desktop: Desktop) -> None:
    events = listen([SELENE])

    desktop.press("F8")
    desktop.tap("a")
    desktop.release("F8")

    assert {event for event in take(events)} == {("press", "Selene"), ("release", "Selene")}


@needs_x_server
def test_listen_when_another_program_holds_the_key_names_it(desktop: Desktop) -> None:
    listen([GANGOLF])

    with pytest.raises(ToolError, match=r"another program already holds the key F9 \(Gangolf\)"):
        listen([SELENE, GANGOLF])


@needs_x_server
def test_x11_keys_when_the_key_does_not_exist_names_it(desktop: Desktop) -> None:
    with pytest.raises(ToolError, match=r"the keyboard has no key F99 \(Selene\)"):
        X11Keys([Target("Selene", "F99", "gangolf", "http://selene")])


@pytest.mark.parametrize(("name", "value"), [("XDG_SESSION_TYPE", "wayland"), ("WAYLAND_DISPLAY", "wayland-0")])
def test_x11_keys_when_the_session_is_wayland_is_refused(
    monkeypatch: pytest.MonkeyPatch, name: str, value: str
) -> None:
    monkeypatch.delenv("XDG_SESSION_TYPE", raising=False)
    monkeypatch.delenv("WAYLAND_DISPLAY", raising=False)
    monkeypatch.setenv(name, value)

    with pytest.raises(ToolError, match="this is a Wayland session"):
        X11Keys([SELENE])


def test_x11_keys_when_there_is_no_desktop_says_so(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("XDG_SESSION_TYPE", raising=False)
    monkeypatch.delenv("WAYLAND_DISPLAY", raising=False)
    monkeypatch.delenv("DISPLAY", raising=False)

    with pytest.raises(ToolError, match="no X11 desktop found"):
        X11Keys([SELENE])
