from __future__ import annotations

import threading
from collections.abc import Iterator
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest

from event_spec import (
    ProviderConfig,
    ProxyMode,
    RateLimitConfig,
    RateLimiter,
    RetryConfig,
    SecretError,
    SecretType,
    Transport,
    TransportError,
    resolve_secret,
)


class FakeClock:
    def __init__(self) -> None:
        self.now = 0.0
        self.sleeps: list[float] = []

    def __call__(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self.now += seconds


# ── resolve_secret ───────────────────────────────────────────────────────────


def test_inline_secret() -> None:
    assert resolve_secret("key") == "key"
    assert resolve_secret("key", SecretType.INLINE) == "key"


@pytest.mark.parametrize("ref", ["MY_KEY", "${MY_KEY}"])
def test_env_var_secret(ref: str, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("MY_KEY", "from-env")
    assert resolve_secret(ref, SecretType.ENV_VAR) == "from-env"


def test_missing_env_var(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("NOT_SET_ANYWHERE", raising=False)
    with pytest.raises(SecretError, match="NOT_SET_ANYWHERE"):
        resolve_secret("${NOT_SET_ANYWHERE}", SecretType.ENV_VAR)


def test_file_secret(tmp_path: Path) -> None:
    path = tmp_path / "key"
    path.write_text("\n  from-file \n", encoding="utf-8")
    assert resolve_secret(str(path), SecretType.FILE) == "from-file"


def test_missing_secret_file(tmp_path: Path) -> None:
    with pytest.raises(SecretError, match="reading secret file"):
        resolve_secret(str(tmp_path / "missing"), SecretType.FILE)


def test_vault_is_not_supported() -> None:
    with pytest.raises(SecretError, match="vault"):
        resolve_secret("path/to/key", SecretType.VAULT)


# ── rewrite_url ──────────────────────────────────────────────────────────────

URL = "https://api2.amplitude.com/batch?x=1"


@pytest.mark.parametrize(
    ("mode", "proxy", "want"),
    [
        (ProxyMode.DIRECT, "https://proxy.example.com", URL),
        (ProxyMode.REVERSE_PROXY, "", URL),
        (
            ProxyMode.REVERSE_PROXY,
            "https://proxy.example.com",
            "https://proxy.example.com/batch?x=1",
        ),
        (
            ProxyMode.REVERSE_PROXY,
            "https://proxy.example.com/amp/",
            "https://proxy.example.com/amp/batch?x=1",
        ),
        (ProxyMode.REVERSE_PROXY, "http://localhost:8080/a", "http://localhost:8080/a/batch?x=1"),
        (ProxyMode.CUSTOM, "https://proxy.example.com/in", "https://proxy.example.com/in"),
        (ProxyMode.CUSTOM, "", URL),
    ],
)
def test_rewrite_url(mode: ProxyMode, proxy: str, want: str) -> None:
    t = Transport(ProviderConfig(proxy_mode=mode, proxy_url=proxy))
    assert t.rewrite_url(URL) == want


def test_invalid_proxy_url() -> None:
    with pytest.raises(ValueError, match="invalid proxy URL"):
        Transport(ProviderConfig(proxy_mode=ProxyMode.REVERSE_PROXY, proxy_url="not a url"))


# ── RateLimiter ──────────────────────────────────────────────────────────────


def test_rate_limiter_allows_a_burst_then_refills() -> None:
    clock = FakeClock()
    rl = RateLimiter(RateLimitConfig(requests_per_second=10, burst_size=3), clock=clock)
    assert [rl.allow() for _ in range(4)] == [True, True, True, False]
    clock.now += 0.1
    assert rl.allow()
    assert not rl.allow()


def test_rate_limiter_defaults() -> None:
    clock = FakeClock()
    rl = RateLimiter(RateLimitConfig(requests_per_second=0), clock=clock)
    assert sum(rl.allow() for _ in range(100)) == 60  # 30 per second, bursts of 60


def test_rate_limiter_wait_sleeps_until_a_token_accrues() -> None:
    clock = FakeClock()
    rl = RateLimiter(
        RateLimitConfig(requests_per_second=4, burst_size=1), clock=clock, sleep=clock.sleep
    )
    rl.wait()
    rl.wait()
    assert clock.sleeps == [pytest.approx(0.25)]


# ── Transport.request ────────────────────────────────────────────────────────


@pytest.fixture
def statuses() -> Iterator[tuple[str, list[int], list[int]]]:
    """A server answering with the queued statuses (then 200), and the ones it sent."""
    queued: list[int] = []
    sent: list[int] = []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self) -> None:
            self.rfile.read(int(self.headers.get("Content-Length") or 0))
            status = queued.pop(0) if queued else 200
            sent.append(status)
            self.send_response(status)
            self.send_header("Content-Length", "0")
            self.end_headers()

        def log_message(self, format: str, *args: object) -> None:
            pass

    httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=httpd.serve_forever, args=(0.01,), daemon=True).start()
    yield f"http://127.0.0.1:{httpd.server_address[1]}/", queued, sent
    httpd.shutdown()
    httpd.server_close()


def test_retries_with_exponential_backoff(statuses: tuple[str, list[int], list[int]]) -> None:
    url, queued, sent = statuses
    queued.extend([500, 429, 503])
    clock = FakeClock()
    retry = RetryConfig(max_retries=3, initial_backoff=0.1, max_backoff=0.3, jitter=False)
    t = Transport(ProviderConfig(retry=retry), sleep=clock.sleep)
    assert t.request("POST", url, b"{}") == 200
    assert sent == [500, 429, 503, 200]
    assert clock.sleeps == pytest.approx([0.1, 0.2, 0.3])


def test_jitter_waits_between_half_and_all_of_the_backoff(
    statuses: tuple[str, list[int], list[int]],
) -> None:
    url, queued, _ = statuses
    queued.extend([500] * 3)
    clock = FakeClock()
    retry = RetryConfig(max_retries=3, initial_backoff=1.0, multiplier=1.0)
    t = Transport(ProviderConfig(retry=retry), sleep=clock.sleep)
    t.request("POST", url, b"{}")
    assert all(0.5 <= s <= 1.0 for s in clock.sleeps)


def test_non_retryable_status_is_returned(statuses: tuple[str, list[int], list[int]]) -> None:
    url, queued, sent = statuses
    queued.append(400)
    t = Transport(sleep=FakeClock().sleep)
    assert t.request("POST", url, b"{}") == 400
    assert sent == [400]


def test_custom_retryable_statuses(statuses: tuple[str, list[int], list[int]]) -> None:
    url, queued, sent = statuses
    queued.extend([418, 500])
    retry = RetryConfig(retryable_statuses=(418,), jitter=False)
    t = Transport(ProviderConfig(retry=retry), sleep=FakeClock().sleep)
    assert t.request("POST", url, b"{}") == 500
    assert sent == [418, 500]


def test_gives_up_after_max_retries(statuses: tuple[str, list[int], list[int]]) -> None:
    url, queued, sent = statuses
    queued.extend([502] * 5)
    t = Transport(ProviderConfig(retry=RetryConfig(max_retries=2)), sleep=FakeClock().sleep)
    with pytest.raises(TransportError) as err:
        t.request("POST", url, b"secret-body")
    assert err.value.status == 502
    assert len(sent) == 3
    assert "after 3 attempt(s): HTTP 502" in str(err.value)
    assert "secret-body" not in str(err.value)
