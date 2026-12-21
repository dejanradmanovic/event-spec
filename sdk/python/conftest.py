"""Fixtures shared by the runtime's tests and the provider packages' tests."""

from __future__ import annotations

from collections.abc import Iterator

import pytest

from tests.http_server import Server, serve


@pytest.fixture
def server() -> Iterator[Server]:
    with serve() as s:
        yield s
