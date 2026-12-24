"""URL handling: endpoint resolution, redaction and Go-compatible form encoding."""

from __future__ import annotations

import base64
import re
import urllib.parse
from collections.abc import Mapping

from .errors import ConfigError

_SCHEME = re.compile(r"^[A-Za-z][A-Za-z0-9+.-]*:")


def parse_absolute(field: str, raw: str) -> urllib.parse.SplitResult:
    """Parses an absolute ``http`` or ``https`` URL, or raises naming ``field``."""
    if not raw.strip():
        raise ConfigError(f"generic-http: {field} is required")
    try:
        url = urllib.parse.urlsplit(raw)
        valid = url.scheme.lower() in ("http", "https") and bool(url.hostname)
        _ = url.port  # raises on a malformed port
    except ValueError:
        valid = False
    if not valid:
        raise ConfigError(
            f"generic-http: {field}: want an absolute http or https URL, got {redact_url(raw)}"
        )
    return url._replace(fragment="")


def resolve_endpoint(
    field: str, base: urllib.parse.SplitResult, endpoint: str
) -> urllib.parse.SplitResult:
    """Returns an absolute endpoint as is, and joins a path to ``base``, keeping base's path.
    A query in either is kept; the endpoint's values win, and a merged query is written with
    its keys sorted, as the Go provider writes it."""
    if endpoint.lower().startswith(("http://", "https://")):
        return parse_absolute(field, endpoint)
    if endpoint.startswith("//") or _SCHEME.match(endpoint):
        raise ConfigError(
            f"generic-http: {field}: want a path such as /v1/track or an absolute http or "
            f"https URL, got {redact_url(endpoint, relative=True)}"
        )
    path, _, query = endpoint.partition("#")[0].partition("?")
    joined = base.path.rstrip("/") + "/" + path.lstrip("/")
    merged = base.query
    if query:
        values = urllib.parse.parse_qs(base.query, keep_blank_values=True)
        values.update(urllib.parse.parse_qs(query, keep_blank_values=True))
        merged = "&".join(
            f"{form_escape(k)}={form_escape(v)}" for k in sorted(values) for v in values[k]
        )
    return base._replace(path=joined, query=merged)


def redact_url(raw: str, *, relative: bool = False) -> str:
    """Keeps a URL's scheme, host and path, and hides its credentials and query values,
    which can hold secrets. With ``relative``, a path such as ``/v1/track?sig=x`` is
    accepted too."""
    try:
        url = urllib.parse.urlsplit(raw)
        if not relative and not (url.scheme and url.netloc):
            return "[unparseable URL]"
        host = url.hostname or ""
        port = f":{url.port}" if url.port is not None else ""
    except ValueError:
        return "[unparseable URL]"
    prefix = ""
    if url.scheme and url.netloc:
        user = "redacted@" if "@" in url.netloc else ""
        prefix = f"{url.scheme}://{user}{host}{port}"
    keys = sorted(urllib.parse.parse_qs(url.query, keep_blank_values=True))
    query = "&".join(f"{form_escape(k)}=redacted" for k in keys)
    return prefix + url.path + (f"?{query}" if query else "")


def form_escape(s: str) -> str:
    """Encodes ``s`` for ``application/x-www-form-urlencoded`` as Go's ``url.QueryEscape``
    does: every byte but letters, digits and ``-_.~`` is escaped, and a space is ``+``."""
    return urllib.parse.quote_plus(s, safe="~")


def form_encode(values: Mapping[str, str]) -> str:
    """Encodes ``values`` with the keys sorted, as Go's ``url.Values.Encode`` does."""
    return "&".join(f"{form_escape(k)}={form_escape(values[k])}" for k in sorted(values))


def move_credentials(url: str) -> tuple[str, str]:
    """Takes ``user:password`` out of ``url`` and returns it as an HTTP Basic
    ``Authorization`` value, as Go's client does. Returns the URL and ``""`` when it has
    none."""
    parts = urllib.parse.urlsplit(url)
    userinfo, at, hostport = parts.netloc.rpartition("@")
    if not at:
        return url, ""
    decoded = urllib.parse.unquote(userinfo)
    basic = "Basic " + base64.b64encode(decoded.encode()).decode()
    return urllib.parse.urlunsplit(parts._replace(netloc=hostport)), basic
