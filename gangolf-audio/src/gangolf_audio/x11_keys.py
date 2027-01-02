"""The keys of the targets on X11."""

import os
import threading
from collections.abc import Callable

from Xlib import XK, X
from Xlib.display import Display as XDisplay
from Xlib.error import BadAccess, CatchError, DisplayError

from gangolf_audio.config import Target
from gangolf_audio.errors import ToolError

LOCKS = (0, X.LockMask, X.Mod2Mask, X.LockMask | X.Mod2Mask)


class X11Keys:
    """Reserves the keys of the targets and reports their presses and releases."""

    def __init__(self, targets: list[Target]) -> None:
        if os.environ.get("XDG_SESSION_TYPE") == "wayland" or os.environ.get("WAYLAND_DISPLAY"):
            raise ToolError("this is a Wayland session, the keys work on X11 only: log in with an X11 session")
        try:
            self._display = XDisplay()
        except DisplayError as error:
            raise ToolError(f"no X11 desktop found: {error}") from error
        self._targets = {self._key_code(target): target for target in targets}

    def listen(self, pressed: Callable[[Target], None], released: Callable[[Target], None]) -> None:
        """Reserve the keys and report every press and release from now on."""
        root = self._display.screen().root
        for code, target in self._targets.items():
            refused = CatchError(BadAccess)
            for lock in LOCKS:
                root.grab_key(code, lock, False, X.GrabModeAsync, X.GrabModeAsync, onerror=refused)
            self._display.sync()
            if refused.get_error():
                raise ToolError(f"another program already holds the key {target.key} ({target.name})")
        threading.Thread(target=self._report, args=(pressed, released), daemon=True).start()

    def _key_code(self, target: Target) -> int:
        code = self._display.keysym_to_keycode(XK.string_to_keysym(target.key))
        if not code:
            raise ToolError(f"the keyboard has no key {target.key} ({target.name})")
        return code

    def _report(self, pressed: Callable[[Target], None], released: Callable[[Target], None]) -> None:
        while True:
            event = self._display.next_event()
            if event.type not in (X.KeyPress, X.KeyRelease) or event.detail not in self._targets:
                continue
            report = pressed if event.type == X.KeyPress else released
            report(self._targets[event.detail])
