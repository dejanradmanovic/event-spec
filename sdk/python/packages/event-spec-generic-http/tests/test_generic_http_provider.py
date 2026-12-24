from __future__ import annotations

import base64
import json
import threading
import time
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from typing import Any

import pytest
from event_spec_generic_http import (
    ClientAuth,
    ConfigError,
    Endpoints,
    GenericHttpConfig,
    GenericHttpError,
    GenericHttpProvider,
    GrantType,
    OAuth2,
    Token,
)
from event_spec_generic_http.tokens import TokenCache, refresh_time
from event_spec_generic_http.urls import (
    form_encode,
    form_escape,
    parse_absolute,
    resolve_endpoint,
)

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    ProviderCapabilities,
    ProviderConfig,
    ProxyMode,
    RateLimitConfig,
    RateLimiter,
    RetryConfig,
    SecretType,
    TrackMessage,
)
from tests.http_server import Reply, Request, Server

TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)


def track(name: str = "Signed Up", **properties: object) -> TrackMessage:
    return TrackMessage(
        message_id=f"m-{name}",
        timestamp=TIME,
        event_name=name,
        properties=properties,
        user_id="u1",
        anonymous_id="",
        context=MessageContext(),
    )


def identify() -> IdentifyMessage:
    return IdentifyMessage(
        message_id="i",
        timestamp=TIME,
        user_id="u1",
        anonymous_id="",
        traits={},
        context=MessageContext(),
    )


def alias() -> AliasMessage:
    return AliasMessage(
        message_id="a", timestamp=TIME, user_id="u2", previous_id="u1", context=MessageContext()
    )


def config(server: Server, retries: int = 0, **kw: Any) -> GenericHttpConfig:
    pc = ProviderConfig(
        batch_size=kw.pop("batch_size", 100),
        flush_interval=kw.pop("flush_interval", 3600),
        retry=RetryConfig(max_retries=retries, initial_backoff=0.001, jitter=False),
        **kw.pop("provider", {}),
    )
    return GenericHttpConfig(base_url=server.url, provider_config=pc, **kw)


def oauth(server: Server, **kw: Any) -> OAuth2:
    settings: dict[str, Any] = {"client_secret": "secret-1", **kw}
    return OAuth2(token_url=f"{server.url}/oauth/token", client_id="client-1", **settings)


class Issuer:
    """Hands out access-1, access-2, … from the token endpoint."""

    def __init__(self) -> None:
        self.count = 0
        self.lock = threading.Lock()

    def reply(self, refresh: bool = False) -> Reply:
        with self.lock:
            self.count += 1
            n = self.count
        body: dict[str, object] = {
            "access_token": f"access-{n}",
            "token_type": "Bearer",
            "expires_in": 3600,
        }
        if refresh:
            body["refresh_token"] = f"refresh-{n + 1}"
        return Reply(200, json.dumps(body).encode(), {"Content-Type": "application/json"})


def paths(server: Server) -> list[str]:
    return [r.path for r in server.requests]


def event_requests(server: Server) -> list[Request]:
    return [r for r in server.requests if r.path != "/oauth/token"]


def auth_header(r: Request) -> str | None:
    return next((v for k, v in r.headers.items() if k.lower() == "authorization"), None)


# --- configuration -------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("message", "edit"),
    [
        ("base_url is required", {"base_url": ""}),
        ("base_url: want an absolute http or https URL", {"base_url": "ftp://x/"}),
        ("base_url: want an absolute http or https URL", {"base_url": "/relative"}),
        ("endpoints.track: want a path", {"endpoints": Endpoints(track="mailto:x")}),
        ("endpoints.page: want a path", {"endpoints": Endpoints(page="//evil/x")}),
        ("method: want POST or PUT", {"method": "PATCH"}),
        ("only one of", {"api_key": "k", "auth": "oauth"}),
        ("only one of", {"api_key": "k", "token_source": lambda: Token("t")}),
        ("Content-Type", {"headers": {"content-type": "text/plain"}}),
        ("Authorization", {"api_key": "k", "headers": {"Authorization": "x"}}),
        ("not a valid header name", {"headers": {"Bad Name": "x"}}),
        ("line break", {"headers": {"X-A": "a\r\nX-B: b"}}),
        ("auth.token_url", {"auth": "bad-token-url"}),
        ("auth.client_id", {"auth": "no-client"}),
        ("auth.refresh_token is required", {"auth": "refresh-without-token"}),
    ],
)
def test_rejects_an_invalid_configuration(
    server: Server, message: str, edit: dict[str, Any]
) -> None:
    autos = {
        "oauth": oauth(server),
        "bad-token-url": OAuth2(token_url="not a url", client_id="c"),
        "no-client": OAuth2(token_url=f"{server.url}/t", client_id=""),
        "refresh-without-token": oauth(server, grant_type=GrantType.REFRESH_TOKEN),
    }
    if isinstance(edit.get("auth"), str):
        edit = {**edit, "auth": autos[edit["auth"]]}
    with pytest.raises(ConfigError, match=message):
        GenericHttpProvider(replace(config(server), **edit))


def test_config_errors_are_value_errors(server: Server) -> None:
    with pytest.raises(ValueError, match="method"):
        GenericHttpProvider(replace(config(server), method="GET"))


def test_an_authorization_header_is_allowed_without_another_auth(server: Server) -> None:
    GenericHttpProvider(config(server, headers={"Authorization": "Token abc"})).shutdown()


def test_resolves_endpoints() -> None:
    base = parse_absolute("b", "https://c.example/api/?tenant=acme&v=1")

    def resolve(e: str) -> str:
        return resolve_endpoint("e", base, e).geturl()

    assert resolve("/track") == "https://c.example/api/track?tenant=acme&v=1"
    assert resolve("v1/t") == "https://c.example/api/v1/t?tenant=acme&v=1"
    assert resolve("/t?v=2&x=a%20b") == "https://c.example/api/t?tenant=acme&v=2&x=a+b"
    assert resolve("https://other.example/m?k=1") == "https://other.example/m?k=1"


def test_encodes_forms_as_go_does() -> None:
    # Go's url.QueryEscape: a space is '+', '*' is escaped and '~' is not.
    assert form_escape("a b*~/\u00e9") == "a+b%2A~%2F%C3%A9"
    assert form_encode({"b": "x y", "a": "1"}) == "a=1&b=x+y"


def test_reads_secrets_by_secret_type(
    server: Server, monkeypatch: pytest.MonkeyPatch, tmp_path: Any
) -> None:
    monkeypatch.setenv("COLLECTOR_KEY", "Token from-env")
    p = GenericHttpProvider(
        config(server, api_key="${COLLECTOR_KEY}", secret_type=SecretType.ENV_VAR)
    )
    p.track(track())
    p.flush()
    assert auth_header(server.requests[-1]) == "Token from-env"
    p.shutdown()

    secret = tmp_path / "secret"
    secret.write_text("file-secret\n")
    issuer = Issuer()
    server.handler = lambda r: issuer.reply() if r.path == "/oauth/token" else Reply(200)
    p = GenericHttpProvider(
        config(
            server,
            auth=oauth(server, client_secret=str(secret), client_auth=ClientAuth.POST),
            secret_type=SecretType.FILE,
        )
    )
    p.track(track())
    p.flush()
    token_request = next(r for r in server.requests if r.path == "/oauth/token")
    assert "client_secret=file-secret" in token_request.body.decode()
    p.shutdown()


def test_redacts_secrets_in_repr(server: Server) -> None:
    cfg = config(
        server,
        headers={"X-Api-Token": "header-secret"},
        auth=oauth(server, refresh_token="refresh-secret", params={"audience": "aud-secret"}),
    )
    cfg = replace(cfg, base_url="https://user:pw@c.example/api?sig=s3cret")
    p = GenericHttpProvider(cfg)
    text = repr(cfg) + repr(p) + str(Token("access-secret"))
    for secret in ("pw", "s3cret", "header-secret", "secret-1", "refresh-secret", "aud-secret"):
        assert secret not in text
    assert "access-secret" not in text
    assert "https://redacted@c.example/api?sig=redacted" in text
    p.shutdown()


def test_reports_every_operation(server: Server) -> None:
    p = GenericHttpProvider(config(server))
    assert p.metadata().capabilities == ProviderCapabilities(
        track=True, identify=True, group=True, page=True, alias=True
    )
    assert p.metadata().name == "generic-http"
    p.shutdown()


# --- sending -------------------------------------------------------------------------------


def test_sends_one_request_per_operation_in_order(server: Server) -> None:
    p = GenericHttpProvider(config(server))
    p.alias(alias())
    p.track(track())
    p.page(
        PageMessage(
            message_id="p",
            timestamp=TIME,
            user_id="u1",
            anonymous_id="",
            name="Home",
            properties={},
            context=MessageContext(),
        )
    )
    p.group(
        GroupMessage(
            message_id="g",
            timestamp=TIME,
            user_id="u1",
            anonymous_id="",
            group_id="acme",
            traits={},
            context=MessageContext(),
        )
    )
    p.identify(identify())
    p.flush()
    assert paths(server) == ["/track", "/identify", "/group", "/page", "/alias"]
    p.shutdown()


def test_splits_batches_by_batch_size(server: Server) -> None:
    p = GenericHttpProvider(config(server, batch_size=2))
    for i in range(5):
        p.track(track(f"e{i}"))
    p.flush()
    names = [[e["event_name"] for e in json.loads(r.body)["batch"]] for r in server.requests]
    # Every event once, in order, at most two to a request.
    assert [n for batch in names for n in batch] == [f"e{i}" for i in range(5)]
    assert all(1 <= len(batch) <= 2 for batch in names)
    p.shutdown()


def test_single_event_mode_sends_bare_objects(server: Server) -> None:
    p = GenericHttpProvider(config(server, single_event=True))
    p.track(track("a"))
    p.track(track("b"))
    p.flush()
    assert [json.loads(r.body)["event_name"] for r in server.requests] == ["a", "b"]
    p.shutdown()


def test_sends_the_api_key_as_is(server: Server) -> None:
    p = GenericHttpProvider(config(server, api_key="Token abc"))
    p.track(track())
    p.flush()
    assert [auth_header(r) for r in server.requests] == ["Token abc"]
    p.shutdown()


def test_retries_server_errors_and_rate_limits(server: Server) -> None:
    server.statuses.extend([503, 429])
    server.default_status = 202
    p = GenericHttpProvider(config(server, retries=3))
    p.track(track())
    p.flush()
    assert len(server.requests) == 3
    # The same body, so the same message_id, on every attempt.
    assert len({r.body for r in server.requests}) == 1
    p.shutdown()


def test_does_not_retry_a_client_error(server: Server) -> None:
    server.default_status = 400
    p = GenericHttpProvider(config(server, retries=3))
    p.track(track())
    with pytest.raises(GenericHttpError, match="HTTP 400") as err:
        p.flush()
    assert err.value.status == 400
    assert len(server.requests) == 1
    p.shutdown()


@pytest.mark.parametrize("status", [302, 307])
def test_does_not_follow_redirects(server: Server, status: int) -> None:
    url = server.url
    server.handler = lambda r: (
        Reply(status, headers={"Location": f"{url}/elsewhere"}) if r.path == "/track" else Reply()
    )
    p = GenericHttpProvider(config(server, api_key="secret-key"))
    p.track(track())
    with pytest.raises(GenericHttpError, match="redirects are not followed") as err:
        p.flush()
    assert "secret-key" not in str(err.value)
    assert paths(server) == ["/track"]
    p.shutdown()


def test_sends_every_operation_and_reports_each_failure(server: Server) -> None:
    server.handler = lambda r: Reply(500) if r.path in ("/track", "/alias") else Reply(200)
    p = GenericHttpProvider(config(server))
    p.track(track())
    p.identify(identify())
    p.alias(alias())
    with pytest.raises(GenericHttpError, match="2 requests failed") as err:
        p.flush()
    assert len(err.value.errors) == 2
    assert paths(server) == ["/track", "/identify", "/alias"]
    p.shutdown()


def test_rejects_a_value_json_cannot_hold(server: Server) -> None:
    p = GenericHttpProvider(config(server))
    with pytest.raises(GenericHttpError, match=r"properties\.bad holds nan"):
        p.track(track(bad=float("nan")))
    with pytest.raises(GenericHttpError, match=r"properties\.obj holds object"):
        p.track(track(obj=object()))
    p.shutdown()


def test_errors_do_not_quote_url_secrets(server: Server) -> None:
    server.default_status = 503
    p = GenericHttpProvider(replace(config(server), base_url=f"{server.url}/api?sig=s3cret"))
    p.track(track())
    with pytest.raises(GenericHttpError) as err:
        p.flush()
    assert "s3cret" not in str(err.value)
    assert "sig=redacted" in str(err.value)
    p.shutdown()


def test_moves_url_credentials_to_basic_auth(server: Server) -> None:
    p = GenericHttpProvider(
        replace(config(server), base_url=server.url.replace("://", "://user:p%40ss@"))
    )
    p.track(track())
    p.flush()
    assert auth_header(server.requests[0]) == "Basic " + base64.b64encode(b"user:p@ss").decode()
    p.shutdown()


def test_sends_through_a_reverse_proxy(server: Server) -> None:
    p = GenericHttpProvider(
        replace(
            config(
                server,
                provider={
                    "proxy_url": f"{server.url}/relay",
                    "proxy_mode": ProxyMode.REVERSE_PROXY,
                },
            ),
            base_url="https://collector.invalid/api",
        )
    )
    p.track(track())
    p.flush()
    assert paths(server) == ["/relay/api/track"]
    p.shutdown()


def test_rate_limits_with_a_burst() -> None:
    limiter = RateLimiter(RateLimitConfig(requests_per_second=10, burst_size=2))
    start = time.monotonic()
    for _ in range(4):
        limiter.wait()
    assert 0.15 <= time.monotonic() - start <= 1
    assert ProviderConfig().rate_limit.requests_per_second == 30


# --- tokens --------------------------------------------------------------------------------


def test_fetches_a_token_once_and_reuses_it(server: Server) -> None:
    issuer = Issuer()
    server.handler = lambda r: issuer.reply() if r.path == "/oauth/token" else Reply(200)
    p = GenericHttpProvider(config(server, auth=oauth(server)))
    p.track(track("a"))
    p.flush()
    p.track(track("b"))
    p.flush()
    assert paths(server) == ["/oauth/token", "/track", "/track"]
    assert all(auth_header(r) == "Bearer access-1" for r in event_requests(server))
    p.shutdown()


def test_refreshes_and_resends_once_on_401(server: Server) -> None:
    issuer = Issuer()

    def handle(r: Request) -> Reply:
        if r.path == "/oauth/token":
            return issuer.reply()
        if auth_header(r) == "Bearer access-1":
            return Reply(401, headers={"WWW-Authenticate": "Bearer"})
        return Reply(200)

    server.handler = handle
    p = GenericHttpProvider(config(server, auth=oauth(server)))
    p.track(track())
    p.flush()
    assert paths(server) == ["/oauth/token", "/track", "/oauth/token", "/track"]
    assert auth_header(server.requests[-1]) == "Bearer access-2"
    p.shutdown()


def test_a_second_401_fails_and_drops_the_token(server: Server) -> None:
    issuer = Issuer()
    server.handler = lambda r: issuer.reply() if r.path == "/oauth/token" else Reply(401)
    p = GenericHttpProvider(config(server, auth=oauth(server)))
    p.track(track("a"))
    with pytest.raises(GenericHttpError, match="HTTP 401"):
        p.flush()
    server.handler = lambda r: issuer.reply() if r.path == "/oauth/token" else Reply(200)
    p.track(track("b"))
    p.flush()
    assert auth_header(server.requests[-1]) == "Bearer access-3"
    p.shutdown()


def test_refreshes_before_the_token_expires() -> None:
    start = datetime(2026, 1, 1, tzinfo=UTC)
    assert refresh_time(start, start + timedelta(seconds=3600)) == start + timedelta(seconds=3540)
    assert refresh_time(start, start + timedelta(seconds=100)) == start + timedelta(seconds=90)
    assert refresh_time(start, None) is None

    now = [start]
    fetches = [0]

    def fetch() -> Token:
        fetches[0] += 1
        return Token(f"t{fetches[0]}", start + timedelta(seconds=100))

    cache = TokenCache(fetch, now=lambda: now[0])
    assert cache.get() == "t1"
    now[0] = start + timedelta(seconds=89)
    assert cache.get() == "t1"
    now[0] = start + timedelta(seconds=90)
    assert cache.get() == "t2"


def test_concurrent_callers_share_one_refresh() -> None:
    fetches = [0]

    def fetch() -> Token:
        time.sleep(0.05)
        fetches[0] += 1
        return Token(f"t{fetches[0]}")

    cache = TokenCache(fetch)
    results: list[str] = []
    threads = [threading.Thread(target=lambda: results.append(cache.get())) for _ in range(10)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    assert fetches[0] == 1
    assert set(results) == {"t1"}
    cache.invalidate("stale")
    assert cache.get() == "t1"
    cache.invalidate("t1")
    assert cache.get() == "t2"


def test_uses_a_rotated_refresh_token(server: Server) -> None:
    issuer = Issuer()
    seen: list[str] = []
    server.handler = lambda r: (
        issuer.reply(refresh=True) if r.path == "/oauth/token" else Reply(401)
    )
    p = GenericHttpProvider(
        config(
            server,
            auth=oauth(
                server,
                grant_type=GrantType.REFRESH_TOKEN,
                refresh_token="refresh-1",
                on_refresh_token=seen.append,
            ),
        )
    )
    p.track(track())
    with pytest.raises(GenericHttpError):
        p.flush()
    forms = [r.body.decode() for r in server.requests if r.path == "/oauth/token"]
    assert len(forms) == 2
    assert "refresh_token=refresh-1" in forms[0]
    assert "refresh_token=refresh-2" in forms[1]
    assert seen == ["refresh-2", "refresh-3"]
    p.shutdown()


def test_retries_the_token_endpoint(server: Server) -> None:
    issuer = Issuer()
    calls = [0]

    def handle(r: Request) -> Reply:
        if r.path != "/oauth/token":
            return Reply(200)
        calls[0] += 1
        return Reply(503) if calls[0] == 1 else issuer.reply()

    server.handler = handle
    p = GenericHttpProvider(config(server, retries=2, auth=oauth(server)))
    p.track(track())
    p.flush()
    assert paths(server) == ["/oauth/token", "/oauth/token", "/track"]
    p.shutdown()


def test_reports_a_token_error_without_secrets(server: Server) -> None:
    server.handler = lambda r: Reply(
        400,
        b'{"error":"invalid_client","error_description":"bad client"}',
        {"Content-Type": "application/json"},
    )
    p = GenericHttpProvider(config(server, auth=oauth(server)))
    p.track(track())
    with pytest.raises(GenericHttpError, match=r"HTTP 400: invalid_client \(bad client\)") as err:
        p.flush()
    assert "secret-1" not in str(err.value)
    assert event_requests(server) == []
    p.shutdown()


def test_uses_an_app_token_source(server: Server) -> None:
    calls = [0]

    def source() -> Token:
        calls[0] += 1
        return Token(f"mine-{calls[0]}")

    server.handler = lambda r: Reply(401) if auth_header(r) == "Bearer mine-1" else Reply(200)
    p = GenericHttpProvider(config(server, token_source=source))
    p.track(track())
    p.flush()
    # Called again after the 401.
    assert [auth_header(r) for r in server.requests] == ["Bearer mine-1", "Bearer mine-2"]
    p.shutdown()
