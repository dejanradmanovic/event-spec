"""A local HTTP server for provider tests: it records requests and answers with queued
statuses, or with whatever ``handler`` returns. The ``server`` fixture in the root
conftest.py starts one per test."""

from __future__ import annotations

import threading
from collections import deque
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from dataclasses import dataclass, field
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


@dataclass
class Request:
    method: str
    path: str
    body: bytes
    headers: dict[str, str]


@dataclass
class Reply:
    """A response from a :attr:`Server.handler`."""

    status: int = 200
    body: bytes = b""
    headers: dict[str, str] = field(default_factory=dict)


@dataclass
class Server:
    url: str = ""
    """The server's root URL, without a trailing slash."""
    requests: list[Request] = field(default_factory=list)
    statuses: deque[int] = field(default_factory=deque)
    """Statuses for the next requests, in order; then ``default_status``."""
    default_status: int = 200
    handler: Callable[[Request], Reply] | None = None
    """When set, answers every request in place of ``statuses``."""
    lock: threading.Lock = field(default_factory=threading.Lock)

    @property
    def bodies(self) -> list[bytes]:
        with self.lock:
            return [r.body for r in self.requests]


@contextmanager
def serve() -> Iterator[Server]:
    state = Server()

    class Handler(BaseHTTPRequestHandler):
        def _handle(self) -> None:
            body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
            request = Request(self.command, self.path, body, dict(self.headers.items()))
            with state.lock:
                state.requests.append(request)
                handler = state.handler
                status = state.statuses.popleft() if state.statuses else state.default_status
            reply = handler(request) if handler is not None else Reply(status)
            self.send_response(reply.status)
            for name, value in reply.headers.items():
                self.send_header(name, value)
            self.send_header("Content-Length", str(len(reply.body)))
            self.end_headers()
            self.wfile.write(reply.body)

        do_GET = do_POST = do_PUT = _handle  # noqa: N815

        def log_message(self, format: str, *args: object) -> None:
            pass

    httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=httpd.serve_forever, args=(0.01,), daemon=True).start()
    state.url = f"http://127.0.0.1:{httpd.server_address[1]}"
    try:
        yield state
    finally:
        httpd.shutdown()
        httpd.server_close()
