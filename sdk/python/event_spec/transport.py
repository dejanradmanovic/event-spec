"""HTTP plumbing shared by the providers that send events over HTTP.

:class:`ProviderConfig` holds the settings every such provider has (batching, retry,
rate limit, proxy, timeouts), :class:`Transport` sends requests with retry and backoff,
:class:`RateLimiter` throttles them, and :func:`resolve_secret` reads an API key from where
the configuration says it is. Everything here uses the standard library only.
"""

from __future__ import annotations

import http.client
import os
import random
import ssl
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from enum import StrEnum
from pathlib import Path

from .errors import EventSpecError
from .queue import DEFAULT_BATCH_SIZE, DEFAULT_FLUSH_INTERVAL, DEFAULT_MAX_SIZE, OverflowPolicy

DEFAULT_TIMEOUT = 30.0
DEFAULT_RETRYABLE_STATUSES = (429, 500, 502, 503, 504)
DEFAULT_REQUESTS_PER_SECOND = 30
"""Amplitude's documented HTTP API limit, used when a provider sets none."""


class SecretType(StrEnum):
    """Where :func:`resolve_secret` reads an API key from."""

    INLINE = "inline"
    """The key itself, written in the configuration. For development only."""
    ENV_VAR = "env_var"
    """The name of an environment variable, as ``NAME`` or ``${NAME}``."""
    FILE = "file"
    """The path of a file holding the key; surrounding whitespace is stripped."""
    VAULT = "vault"
    """A secrets manager. Not supported yet: resolving one raises."""


class ProxyMode(StrEnum):
    """How :meth:`Transport.rewrite_url` routes requests."""

    DIRECT = "direct"
    """Straight to the vendor's URL."""
    REVERSE_PROXY = "reverse_proxy"
    """To ``proxy_url``'s scheme and host, with the vendor's path appended to its path, so
    requests go through your own domain and are not blocked as third-party traffic."""
    CUSTOM = "custom"
    """To ``proxy_url`` exactly, in place of the vendor's URL."""


@dataclass(frozen=True)
class RetryConfig:
    """Retry with exponential backoff for failed requests. Durations are in seconds."""

    max_retries: int = 3
    initial_backoff: float = 0.1
    max_backoff: float = 30.0
    multiplier: float = 2.0
    jitter: bool = True
    """Wait a random time between half the backoff and all of it, so clients that failed
    together don't retry together."""
    retryable_statuses: tuple[int, ...] = DEFAULT_RETRYABLE_STATUSES
    """HTTP statuses that are retried. Network errors and timeouts always are."""


@dataclass(frozen=True)
class RateLimitConfig:
    """A token bucket: ``requests_per_second`` on average, bursts of up to ``burst_size``."""

    requests_per_second: int = DEFAULT_REQUESTS_PER_SECOND
    burst_size: int = 0
    """``0`` means twice ``requests_per_second``."""


@dataclass(frozen=True)
class ProviderConfig:
    """Settings common to providers that send over HTTP. Durations are in seconds."""

    batch_size: int = DEFAULT_BATCH_SIZE
    flush_interval: float = DEFAULT_FLUSH_INTERVAL
    max_queue_size: int = DEFAULT_MAX_SIZE
    overflow_policy: OverflowPolicy = OverflowPolicy.DROP_OLDEST
    retry: RetryConfig = field(default_factory=RetryConfig)
    rate_limit: RateLimitConfig = field(default_factory=RateLimitConfig)
    proxy_url: str = ""
    proxy_mode: ProxyMode = ProxyMode.DIRECT
    timeout: float = DEFAULT_TIMEOUT
    """Per request attempt."""
    ssl_context: ssl.SSLContext | None = None
    """TLS settings, such as a private CA. ``None`` uses the system defaults."""
    request_headers: Callable[[], Mapping[str, str]] | None = None
    """Extra headers for every request attempt, retries included, such as the trace context.
    Called in the thread that sends the request, so it sees that thread's current context. The
    provider's own headers take precedence."""


class SecretError(EventSpecError):
    """Raised by :func:`resolve_secret` when the key can't be read."""


class TransportError(EventSpecError):
    """Raised by :class:`Transport` when a request still fails after its retries.

    The message names the method, URL and last status or error, never the request body,
    which is where providers put API keys.
    """

    def __init__(self, message: str, status: int | None = None) -> None:
        super().__init__(message)
        self.status = status


def resolve_secret(value: str, secret_type: SecretType = SecretType.INLINE) -> str:
    """Returns the API key that ``value`` refers to under ``secret_type``."""
    if secret_type is SecretType.INLINE:
        return value
    if secret_type is SecretType.ENV_VAR:
        name = value[2:-1] if value.startswith("${") and value.endswith("}") else value
        resolved = os.environ.get(name, "")
        if not resolved:
            raise SecretError(f"environment variable {name!r} is not set")
        return resolved
    if secret_type is SecretType.FILE:
        try:
            return Path(value).read_text(encoding="utf-8").strip()
        except OSError as err:
            raise SecretError(f"reading secret file {value!r}: {err.strerror}") from None
    raise SecretError(f"secret type {secret_type.value!r} is not supported")


class RateLimiter:
    """A thread-safe token bucket. The bucket starts full."""

    def __init__(
        self,
        config: RateLimitConfig | None = None,
        *,
        clock: Callable[[], float] = time.monotonic,
        sleep: Callable[[float], None] = time.sleep,
    ) -> None:
        config = config or RateLimitConfig()
        rate = config.requests_per_second
        if rate <= 0:
            rate = DEFAULT_REQUESTS_PER_SECOND
        self._rate = float(rate)
        self._burst = float(config.burst_size if config.burst_size > 0 else rate * 2)
        self._tokens = self._burst
        self._clock = clock
        self._sleep = sleep
        self._last = clock()
        self._lock = threading.Lock()

    def allow(self) -> bool:
        """Takes a token if one is available, without waiting."""
        with self._lock:
            self._refill()
            if self._tokens < 1:
                return False
            self._tokens -= 1
            return True

    def wait(self) -> None:
        """Takes a token, waiting for one to accrue if the bucket is empty."""
        while True:
            with self._lock:
                self._refill()
                if self._tokens >= 1:
                    self._tokens -= 1
                    return
                delay = (1 - self._tokens) / self._rate
            self._sleep(delay)

    def _refill(self) -> None:
        now = self._clock()
        elapsed = now - self._last
        if elapsed > 0:
            self._tokens = min(self._burst, self._tokens + elapsed * self._rate)
            self._last = now


@dataclass(frozen=True)
class HTTPResponse:
    """What :meth:`Transport.send` returns: the final status and body."""

    status: int
    body: bytes = b""


class _RefuseRedirects(urllib.request.HTTPRedirectHandler):
    """Makes a 3xx the response, instead of following it."""

    def redirect_request(self, *args: object, **kwargs: object) -> None:
        return None


class Transport:
    """Sends HTTP requests with retry, exponential backoff and proxy rewriting.

    With ``follow_redirects=False`` a 3xx response is returned as it is, so a request's
    headers, credentials included, never go to the address the response names.
    """

    def __init__(
        self,
        config: ProviderConfig | None = None,
        *,
        sleep: Callable[[float], None] = time.sleep,
        follow_redirects: bool = True,
    ) -> None:
        self._config = config or ProviderConfig()
        if self._config.proxy_mode is not ProxyMode.DIRECT and self._config.proxy_url:
            proxy = urllib.parse.urlsplit(self._config.proxy_url)
            if not proxy.scheme or not proxy.netloc:
                raise ValueError(f"invalid proxy URL {self._config.proxy_url!r}")
        self._retryable = frozenset(self._config.retry.retryable_statuses)
        self._sleep = sleep
        handlers: list[urllib.request.BaseHandler] = [
            urllib.request.HTTPSHandler(context=self._config.ssl_context)
        ]
        if not follow_redirects:
            handlers.append(_RefuseRedirects())
        self._opener = urllib.request.build_opener(*handlers)

    def rewrite_url(self, url: str) -> str:
        """Returns where a request for the vendor's ``url`` goes under the proxy mode."""
        cfg = self._config
        if cfg.proxy_mode is ProxyMode.DIRECT or not cfg.proxy_url:
            return url
        if cfg.proxy_mode is ProxyMode.CUSTOM:
            return cfg.proxy_url
        proxy = urllib.parse.urlsplit(cfg.proxy_url)
        target = urllib.parse.urlsplit(url)
        path = target.path
        base = proxy.path.rstrip("/")
        if base:
            path = base + "/" + target.path.lstrip("/")
        return urllib.parse.urlunsplit(
            (proxy.scheme, proxy.netloc, path, target.query, target.fragment)
        )

    def request(
        self,
        method: str,
        url: str,
        body: bytes | None = None,
        headers: Mapping[str, str] | None = None,
    ) -> int:
        """Sends the request and returns the response status.

        Retries network errors, timeouts and retryable statuses. Any other status, success
        or not, is returned to the caller. Raises :class:`TransportError` when the retries
        run out.
        """
        return self.send(method, url, body, headers).status

    def send(
        self,
        method: str,
        url: str,
        body: bytes | None = None,
        headers: Mapping[str, str] | None = None,
        *,
        attempt_headers: Callable[[], Mapping[str, str]] | None = None,
    ) -> HTTPResponse:
        """Like :meth:`request`, but returns the final response's body too.

        ``attempt_headers``, when set, is called before each attempt and its headers are added
        to that attempt only, for headers that change from one attempt to the next."""
        retry = self._config.retry
        backoff = retry.initial_backoff
        last = ""
        last_status: int | None = None
        for attempt in range(retry.max_retries + 1):
            if attempt > 0:
                self._sleep(
                    backoff / 2 + random.uniform(0, backoff / 2) if retry.jitter else backoff
                )
                backoff = min(backoff * retry.multiplier, retry.max_backoff)
            sent = dict(headers or {})
            if self._config.request_headers is not None:
                sent = {**self._config.request_headers(), **sent}
            if attempt_headers is not None:
                sent.update(attempt_headers())
            req = urllib.request.Request(url, data=body, headers=sent, method=method)
            try:
                with self._opener.open(req, timeout=self._config.timeout) as resp:
                    status = int(resp.status)
                    data = resp.read()
            except urllib.error.HTTPError as err:
                status = err.code
                try:
                    data = err.read()
                except (OSError, http.client.HTTPException):
                    data = b""
                err.close()
            except (OSError, http.client.HTTPException) as err:
                reason = err.reason if isinstance(err, urllib.error.URLError) else err
                last, last_status = f"{type(reason).__name__}: {reason}", None
                continue
            if status not in self._retryable:
                return HTTPResponse(status, data)
            last, last_status = f"HTTP {status}", status
        raise TransportError(
            f"{method} {url} failed after {retry.max_retries + 1} attempt(s): {last}",
            status=last_status,
        )
