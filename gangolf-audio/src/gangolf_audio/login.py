"""Asking for the API keys of the targets."""

import json
from getpass import getpass

from gangolf_audio.api_keys import ApiKeys, is_api_key
from gangolf_audio.config import Target
from gangolf_audio.display import Display
from gangolf_audio.message_api import NotReachedError, exchange

OWN_ACCOUNT = {"divoid": "/users/me", "gangolf": "/v3/users/current"}
WRITE_PERMISSIONS = {"divoid": {"write", "admin"}, "gangolf": {"host", "admin"}}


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
        status, answer = exchange(target, api_key, "GET", OWN_ACCOUNT[target.kind])
    except NotReachedError:
        doubt = "server not reached"
    else:
        permissions = _permissions(answer)
        if status in (401, 403):
            display.api_key_refused(target.name, f"HTTP {status}")
            return
        if status is None:
            doubt = "connection broke before the answer"
        elif status != 200:
            doubt = f"HTTP {status}"
        elif permissions is None:
            doubt = "the server answered something else"
        elif WRITE_PERMISSIONS[target.kind].isdisjoint(permissions):
            display.api_key_refused(target.name, "it may not send messages")
            return
        else:
            doubt = None
    api_keys.store(target.name, api_key)
    display.api_key_stored(target.name, doubt)


def _permissions(answer: bytes) -> list[str] | None:
    try:
        account = json.loads(answer)
    except ValueError:
        return None
    match account:
        case {"permissions": [*permissions]}:
            return [permission for permission in permissions if isinstance(permission, str)]
    return None
