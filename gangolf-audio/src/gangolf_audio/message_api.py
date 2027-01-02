"""Requests to the servers of the targets."""

import http.client
import json
from contextlib import closing
from urllib.parse import urlsplit

from gangolf_audio.config import Target

CONNECT_SECONDS = 5
ANSWER_SECONDS = 35


class NotReachedError(Exception):
    """A server that did not accept the connection, so nothing was sent."""


def exchange(
    target: Target, api_key: str, method: str, route: str, message: dict | None = None
) -> tuple[int | None, bytes]:
    """Make one request and return the status, None if the connection broke, and for a GET the answer."""
    address = urlsplit(target.address)
    connect = http.client.HTTPSConnection if address.scheme == "https" else http.client.HTTPConnection
    with closing(connect(address.netloc, timeout=CONNECT_SECONDS)) as connection:
        try:
            connection.connect()
        except OSError as error:
            raise NotReachedError from error
        connection.sock.settimeout(ANSWER_SECONDS)
        body = None if message is None else json.dumps(message)
        headers = {"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"}
        try:
            connection.request(method, address.path.rstrip("/") + route, body, headers)
            response = connection.getresponse()
            return response.status, response.read() if method == "GET" else b""
        except (OSError, http.client.HTTPException):
            return None, b""
