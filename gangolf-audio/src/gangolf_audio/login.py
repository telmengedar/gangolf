"""Asking for the API keys of the targets."""

import json
from getpass import getpass

from gangolf_audio.api_keys import ApiKeys, is_api_key
from gangolf_audio.config import Target
from gangolf_audio.display import Display
from gangolf_audio.message_api import NotReachedError, exchange

CHECK_ROUTES = {"divoid": "/messages?count=1", "gangolf": "/v3/users/current"}
GANGOLF_SENDING = {"host", "admin"}


def log_in(target: Target, api_keys: ApiKeys, display: Display) -> None:
    """Ask for the API key of a target, check it with a read and store it unless it is refused."""
    api_key = getpass(f"API key for {target.name} (Enter alone changes nothing): ").strip()
    if not api_key:
        display.api_key_unchanged(target.name)
        return
    if not is_api_key(api_key):
        display.api_key_refused(target.name, "this is not an API key")
        return
    display.api_key_checking(target.name)
    try:
        status, answer = exchange(target, api_key, "GET", CHECK_ROUTES[target.kind])
    except NotReachedError:
        doubt = "server not reached"
    else:
        accepted = _accepted(target.kind, answer)
        if status in (401, 403):
            display.api_key_refused(target.name, f"HTTP {status}")
            return
        if status is None:
            doubt = "connection broke before the answer"
        elif status != 200:
            doubt = f"HTTP {status}"
        elif accepted is None:
            doubt = "the server answered something else"
        elif not accepted:
            display.api_key_refused(target.name, "it may not send messages")
            return
        else:
            doubt = None
    api_keys.store(target.name, api_key)
    display.api_key_stored(target.name, doubt)


def _accepted(kind: str, answer: bytes) -> bool | None:
    try:
        content = json.loads(answer)
    except ValueError:
        return None
    match kind, content:
        case "divoid", {"result": [*_]}:
            return True
        case "gangolf", {"permissions": [*permissions]}:
            return any(permission in permissions for permission in GANGOLF_SENDING)
    return None
