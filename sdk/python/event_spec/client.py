"""The Client: merges context, runs hooks and dispatches events to providers.

The API is synchronous, so it can be called from Django, Flask, scripts and Celery tasks
without an event loop. Providers are expected not to block on the network (they buffer with
:class:`~event_spec.queue.EventQueue`), so a call costs the hooks plus an enqueue per
provider. Providers are called one after another in registration order; a provider that
raises is recorded as failed without affecting the others.
"""

from __future__ import annotations

import logging
import threading
import time
import uuid
from collections.abc import Callable, Iterable, Mapping, Sequence
from contextlib import AbstractContextManager, ExitStack
from dataclasses import dataclass, field, replace
from datetime import UTC, datetime
from enum import StrEnum
from typing import Any

from .context import AnalyticsContext, TransactionContext, current_transaction, merge
from .errors import EventDroppedError
from .hooks import EventEnvelope, Hook, HookContext, HookHints, HookResult, Operation
from .provider import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    Provider,
    TrackMessage,
)

logger = logging.getLogger("event_spec")


class EventStatus(StrEnum):
    """An event's lifecycle state in the spec."""

    ACTIVE = "active"
    DRAFT = "draft"
    DEPRECATED = "deprecated"
    DELETED = "deleted"


@dataclass(frozen=True)
class Event:
    """A track event. Generated wrappers build these; hand-written calls can too."""

    name: str
    properties: Mapping[str, object] = field(default_factory=dict)
    status: EventStatus = EventStatus.ACTIVE
    """Generated wrappers set ``EventStatus.DRAFT`` for draft events, which the client then
    drops unless it was created with ``allow_draft_dispatch=True``."""


class PropertyPriority(StrEnum):
    """Which value providers get when an event property and a context attribute share a
    name."""

    EVENT_WINS = "event_wins"
    """The event's value (the default)."""
    CONTEXT_WINS = "context_wins"
    """The context's value."""
    MERGE = "merge"
    """Two mappings merged key by key, recursively, the event's values winning on conflicts.
    When either value isn't a mapping, the event's value wins."""


@dataclass(frozen=True)
class ProviderOverride:
    """What one destination gets for a call under other names."""

    event_name: str | None = None
    """Replaces a track call's event name; ``None`` or empty keeps it."""
    property_map: Mapping[str, str] = field(default_factory=dict)
    """Renames the properties (or traits) the provider gets, from the name the event spec
    declares to the provider's name. A property it doesn't list keeps its name; a renamed
    property replaces one the call sends under the new name. A key with a dot, such as
    ``shipping_address.city``, is a path into an object property: that field moves to a
    top-level property of the new name, and an object the move leaves empty is removed."""


@dataclass(frozen=True)
class TrackOptions:
    """Per-call options for ``track``, ``identify``, ``group``, ``page`` and ``alias``."""

    context: AnalyticsContext | None = None
    """Level-4 (invocation) context: overrides every other level for this call."""
    hints: HookHints = field(default_factory=dict)
    """Passed to every hook stage."""
    noop: bool = False
    """Drop the call without dispatching it. Generated wrappers set this for draft events."""
    status: EventStatus | None = None
    """The event's lifecycle status, for a call with no :class:`Event` to carry it:
    ``identify``, ``group``, ``page`` and ``alias``. A draft call is dropped unless the client
    was created with ``allow_draft_dispatch=True``, as a draft ``track`` is. Generated wrappers
    for draft identify, group, page and alias events set it; ``track`` takes the status from
    :attr:`Event.status`."""
    destinations: Sequence[str] | None = None
    """Send the call only to the providers with these destination names: the name given to
    :meth:`Client.add_named_provider` or ``named_providers``, or else the provider's type
    name, ``metadata().name``. ``None`` or empty: every provider. Generated wrappers set it
    from the event spec's ``destinations`` when the caller hasn't."""
    context_properties: Sequence[str] | None = None
    """Attach only these context attributes to the call: the merged context's other
    attributes are dropped before hooks and providers see it. The context's ``user_id`` and
    ``anonymous_id`` are always kept. ``None`` or empty: every attribute. Generated wrappers
    set it from the event spec's ``context_properties`` when the caller hasn't."""
    property_priority: PropertyPriority | None = None
    """How a property that is also a context attribute is resolved, for the properties every
    provider gets. ``None`` means :attr:`PropertyPriority.EVENT_WINS`. Hooks see the event's
    own properties. Generated wrappers set it from the event spec's ``property_priority``."""
    provider_overrides: Mapping[str, ProviderOverride] | None = None
    """Renames the event name and properties per destination, keyed by destination name or
    by provider type name, ``metadata().name``. A provider takes the override under its
    destination name when there is one, else the one under its type name; with neither it
    gets the call unchanged. Hooks see the spec's own names. ``None`` or empty: no overrides.
    Generated wrappers set it from the event spec's ``provider_overrides``."""


class DeliveryState(StrEnum):
    ACCEPTED = "accepted"
    DELIVERED = "delivered"
    FAILED = "failed"
    DROPPED = "dropped"


@dataclass(frozen=True)
class ProviderResult:
    provider_name: str
    state: DeliveryState
    latency: float
    """Seconds spent in the provider call."""
    error: Exception | None = None


@dataclass(frozen=True)
class DispatchResult:
    """Per-provider outcomes of one call, returned by :meth:`Client.track_detailed`."""

    success: Sequence[ProviderResult] = ()
    failed: Sequence[ProviderResult] = ()
    dropped: bool = False
    """True when the event was dropped on purpose before any provider saw it: a noop or
    draft call, or a hook that raised :class:`~event_spec.errors.EventDroppedError` (such as
    sampling)."""
    drop_reason: str = ""
    """Why: ``"noop"``, ``"draft"``, or the hook's :attr:`EventDroppedError.reason`."""

    @property
    def partial_success(self) -> bool:
        """True if at least one provider accepted the event."""
        return len(self.success) > 0


_ProviderCall = Callable[[Provider, str, datetime, EventEnvelope], None]


class Client:
    """Sends events to its providers.

    Thread-safe: one client can be shared by every thread of a service.
    """

    def __init__(
        self,
        providers: Iterable[Provider] = (),
        *,
        named_providers: Mapping[str, Provider] | None = None,
        context: AnalyticsContext | None = None,
        hooks: Iterable[Hook] = (),
        allow_draft_dispatch: bool = False,
    ) -> None:
        """``providers`` are matched against an event's destinations by their type name,
        ``metadata().name``; ``named_providers`` by their key, so two providers of the same
        type can be told apart."""
        self._lock = threading.Lock()
        self._providers: list[Provider] = list(providers)
        # The destination name of each provider, in the same order; None means its type name.
        self._names: list[str | None] = [None] * len(self._providers)
        for name, p in (named_providers or {}).items():
            self._providers.append(p)
            self._names.append(name)
        self._hooks: list[Hook] = list(hooks)
        self._context = context or AnalyticsContext()
        # The destination names this client has warned about; shared with its transactions.
        self._warned: set[str] = set()
        self._allow_draft = allow_draft_dispatch
        self._transaction: TransactionContext | None = None

    # ── configuration ──────────────────────────────────────────────────────

    def add_provider(self, *providers: Provider) -> None:
        with self._lock:
            self._providers.extend(providers)
            self._names.extend([None] * len(providers))

    def add_named_provider(self, name: str, provider: Provider) -> None:
        """Adds a provider under a destination name. An event whose spec lists destinations
        is sent only to the providers named in it."""
        with self._lock:
            self._providers.append(provider)
            self._names.append(name)

    def set_providers(self, *providers: Provider) -> None:
        with self._lock:
            self._providers = list(providers)
            self._names = [None] * len(self._providers)

    def add_hooks(self, *hooks: Hook) -> None:
        with self._lock:
            self._hooks.extend(hooks)

    def set_context(self, context: AnalyticsContext) -> None:
        """Replaces the client-level (level 3) context."""
        with self._lock:
            self._context = context

    def with_transaction(self, tx: TransactionContext) -> Client:
        """Returns a copy of this client with ``tx`` bound at level 2.

        An explicit alternative to :func:`event_spec.transaction` for code that passes a
        client around instead of relying on ambient state. When both are present, this one
        wins over the ambient transaction.
        """
        with self._lock:
            clone = Client(
                self._providers,
                context=self._context,
                hooks=self._hooks,
                allow_draft_dispatch=self._allow_draft,
            )
            clone._names = list(self._names)
            clone._warned = self._warned
        clone._transaction = tx
        return clone

    # ── operations ─────────────────────────────────────────────────────────

    def track(self, event: Event, options: TrackOptions | None = None) -> None:
        """Sends a track event to every provider.

        Raises only when the event is rejected before dispatch: a hook raised (for example
        a validation error, or a deleted event). Per-provider failures are reported by
        :meth:`track_detailed` instead. A dropped event (noop, draft, sampled out) is not
        an error.
        """
        self.track_detailed(event, options)

    def track_detailed(self, event: Event, options: TrackOptions | None = None) -> DispatchResult:
        """Like :meth:`track`, and returns every provider's outcome."""

        def call(p: Provider, msg_id: str, ts: datetime, env: EventEnvelope) -> None:
            p.track(
                TrackMessage(
                    message_id=msg_id,
                    timestamp=ts,
                    event_name=env.event_name,
                    properties=env.properties,
                    user_id=env.context.user_id,
                    anonymous_id=env.context.anonymous_id,
                    context=build_message_context(env.context),
                )
            )

        return self._dispatch("track", event.name, event.status, event.properties, options, call)

    def identify(
        self,
        user_id: str,
        traits: Mapping[str, object] | None = None,
        options: TrackOptions | None = None,
    ) -> None:
        def call(p: Provider, msg_id: str, ts: datetime, env: EventEnvelope) -> None:
            p.identify(
                IdentifyMessage(
                    message_id=msg_id,
                    timestamp=ts,
                    user_id=env.context.user_id or user_id,
                    anonymous_id=env.context.anonymous_id,
                    traits=env.properties,
                    context=build_message_context(env.context),
                )
            )

        self._dispatch(
            "identify", "$identify", _call_status(options), traits or {}, options, call, user_id
        )

    def group(
        self,
        group_id: str,
        traits: Mapping[str, object] | None = None,
        options: TrackOptions | None = None,
    ) -> None:
        def call(p: Provider, msg_id: str, ts: datetime, env: EventEnvelope) -> None:
            gid = env.properties.get("group_id", group_id)
            p.group(
                GroupMessage(
                    message_id=msg_id,
                    timestamp=ts,
                    user_id=env.context.user_id,
                    anonymous_id=env.context.anonymous_id,
                    group_id=str(gid),
                    traits=env.properties,
                    context=build_message_context(env.context),
                )
            )

        props = {**(traits or {}), "group_id": group_id}
        self._dispatch("group", "$group", _call_status(options), props, options, call)

    def page(
        self,
        name: str,
        properties: Mapping[str, object] | None = None,
        options: TrackOptions | None = None,
    ) -> None:
        def call(p: Provider, msg_id: str, ts: datetime, env: EventEnvelope) -> None:
            page_name = env.properties.get("name", name)
            p.page(
                PageMessage(
                    message_id=msg_id,
                    timestamp=ts,
                    user_id=env.context.user_id,
                    anonymous_id=env.context.anonymous_id,
                    name=str(page_name),
                    properties=env.properties,
                    context=build_message_context(env.context),
                )
            )

        props = {**(properties or {}), "name": name}
        self._dispatch("page", "$page", _call_status(options), props, options, call)

    def alias(self, user_id: str, previous_id: str, options: TrackOptions | None = None) -> None:
        def call(p: Provider, msg_id: str, ts: datetime, env: EventEnvelope) -> None:
            # The message keeps the explicit user_id: it is the identity being aliased to.
            p.alias(
                AliasMessage(
                    message_id=msg_id,
                    timestamp=ts,
                    user_id=user_id,
                    previous_id=previous_id,
                    context=build_message_context(env.context),
                )
            )

        self._dispatch("alias", "$alias", _call_status(options), {}, options, call, user_id)

    def flush(self) -> None:
        """Flushes every provider. Raises :class:`ExceptionGroup` if any of them failed."""
        self._each_provider("flush", lambda p: p.flush())

    def shutdown(self) -> None:
        """Flushes and shuts down every provider. Raises :class:`ExceptionGroup` if any of
        them failed."""
        self._each_provider("shutdown", lambda p: p.shutdown())

    # ── pipeline ───────────────────────────────────────────────────────────

    def _snapshot(self) -> tuple[list[Provider], list[Hook], AnalyticsContext, bool]:
        with self._lock:
            return list(self._providers), list(self._hooks), self._context, self._allow_draft

    def _destined(
        self, event_name: str, destinations: Sequence[str] | None
    ) -> list[tuple[Provider, str]]:
        """The providers whose destination name is in ``destinations``, each with that name;
        all when it's empty.

        Warns, once per name for the client, about each destination no provider is
        registered under: the event isn't sent there."""
        with self._lock:
            named = [
                (p, name or _provider_name(p))
                for p, name in zip(self._providers, self._names, strict=True)
            ]
            if not destinations:
                return named
            wanted = set(destinations)
            unregistered = sorted(wanted - {name for _, name in named} - self._warned)
            self._warned.update(unregistered)
        for name in unregistered:
            logger.warning(
                'event-spec: no provider is registered under destination "%s"; events sent there '
                'are dropped (event "%s")',
                name,
                event_name,
            )
        return [(p, name) for p, name in named if name in wanted]

    def _merged_context(
        self, client_ctx: AnalyticsContext, options: TrackOptions | None
    ) -> AnalyticsContext:
        result = _global_state.context()  # level 1
        ambient = current_transaction()
        if ambient is not None:
            result = merge(result, ambient)  # level 2, from event_spec.transaction()
        if self._transaction is not None:
            result = merge(result, self._transaction)  # level 2, from with_transaction()
        result = merge(result, client_ctx)  # level 3
        if options is not None and options.context is not None:
            result = merge(result, options.context)  # level 4
        return result

    def _dispatch(
        self,
        operation: Operation,
        event_name: str,
        status: EventStatus,
        properties: Mapping[str, object],
        options: TrackOptions | None,
        call: _ProviderCall,
        identity: str = "",
    ) -> DispatchResult:
        """``identity`` is the user an identify or alias call names. When the merged context
        has no user ID it becomes the context's, so hooks see the identified user; an ambient
        one is kept."""
        providers, client_hooks, client_ctx, allow_draft = self._snapshot()
        is_draft = status is EventStatus.DRAFT
        if is_draft and not allow_draft:
            return DispatchResult(dropped=True, drop_reason="draft")
        if options is not None and options.noop and not (is_draft and allow_draft):
            return DispatchResult(dropped=True, drop_reason="noop")

        hints: HookHints = options.hints if options is not None else {}
        merged = self._merged_context(client_ctx, options)
        if identity and not merged.user_id:
            merged = replace(merged, user_id=identity)
        if options is not None and options.context_properties:
            keep = set(options.context_properties)
            merged = replace(
                merged, attributes={k: v for k, v in merged.attributes.items() if k in keep}
            )
        hooks = [
            *_global_state.hooks(),
            *client_hooks,
            *(h for p in providers for h in p.hooks()),
        ]

        # Hooks come from every provider; the call goes only to the event's destinations.
        destined = self._destined(event_name, options.destinations if options is not None else None)
        # The envelope holds a copy, so hooks can't reach the caller's mapping.
        env = EventEnvelope(event_name=event_name, properties=dict(properties), context=merged)
        hc = HookContext(operation=operation, event_name=event_name, context=merged, message=env)
        # Hooks with scopes, found once. Without any, the call runs as it always has.
        call_scoped = [h for h in hooks if getattr(h, "call_scope", None) is not None]
        provider_scoped = [h for h in hooks if getattr(h, "provider_scope", None) is not None]
        if not call_scoped:
            try:
                env, hc = self._run_before(hooks, hc, hints, None)
            except EventDroppedError as err:
                return DispatchResult(dropped=True, drop_reason=err.reason)
            env = _resolve_collisions(env, options)
            return self._dispatch_providers(
                destined, hooks, provider_scoped, hc, env, hints, call, options
            )
        try:
            with ExitStack() as stack:
                env, hc = self._run_before(hooks, hc, hints, stack)
                env = _resolve_collisions(env, options)
                return self._dispatch_providers(
                    destined, hooks, provider_scoped, hc, env, hints, call, options
                )
        except EventDroppedError as err:
            return DispatchResult(dropped=True, drop_reason=err.reason)

    @staticmethod
    def _run_before(
        hooks: Sequence[Hook],
        hc: HookContext,
        hints: HookHints,
        stack: ExitStack | None,
    ) -> tuple[EventEnvelope, HookContext]:
        """Runs every ``before``, entering each hook's ``call_scope`` on ``stack`` right after
        its ``before``, so the rest of the call runs inside it."""
        env = hc.message
        for hook in hooks:
            replaced = hook.before(hc, hints)
            if replaced is not None:
                env = replaced
                hc = HookContext(
                    operation=hc.operation,
                    event_name=env.event_name,
                    context=env.context,
                    message=env,
                )
            if stack is not None:
                scope: Callable[[HookContext], AbstractContextManager[object] | None] | None = (
                    getattr(hook, "call_scope", None)
                )
                if scope is not None and (manager := scope(hc)) is not None:
                    stack.enter_context(manager)
        return env, hc

    @staticmethod
    def _dispatch_providers(
        providers: Sequence[tuple[Provider, str]],
        hooks: Sequence[Hook],
        provider_scoped: Sequence[Hook],
        hc: HookContext,
        env: EventEnvelope,
        hints: HookHints,
        call: _ProviderCall,
        options: TrackOptions | None,
    ) -> DispatchResult:
        success: list[ProviderResult] = []
        failed: list[ProviderResult] = []
        reverse = hooks[::-1]

        overrides = options.provider_overrides if options is not None else None
        for p, dest in providers:
            name = _provider_name(p)
            per_provider = _with_provider(hc, name)
            sent = _apply_override(env, hc.operation, overrides, dest, name)
            managers = [
                m
                for h in provider_scoped
                if (m := h.provider_scope(per_provider)) is not None  # type: ignore[attr-defined]
            ]
            if not managers:
                _deliver(p, name, per_provider, sent, hints, call, reverse, success, failed)
                continue
            with ExitStack() as stack:
                for manager in managers:
                    stack.enter_context(manager)
                _deliver(p, name, per_provider, sent, hints, call, reverse, success, failed)

        return DispatchResult(success=success, failed=failed)

    def _each_provider(self, what: str, fn: Callable[[Provider], None]) -> None:
        providers, _, _, _ = self._snapshot()
        errors: list[Exception] = []
        for p in providers:
            try:
                fn(p)
            except Exception as err:
                err.add_note(f"provider: {_provider_name(p)}")
                errors.append(err)
        if errors:
            raise ExceptionGroup(f"{what} failed for {len(errors)} provider(s)", errors)


def _deliver(
    p: Provider,
    name: str,
    per_provider: HookContext,
    env: EventEnvelope,
    hints: HookHints,
    call: _ProviderCall,
    reverse: Sequence[Hook],
    success: list[ProviderResult],
    failed: list[ProviderResult],
) -> None:
    """Sends to one provider and runs its ``after`` or ``error``, then ``finally_``."""
    start = time.perf_counter()
    error: Exception | None = None
    try:
        call(p, str(uuid.uuid4()), datetime.now(UTC), env)
    except Exception as err:
        error = err
    latency = time.perf_counter() - start
    if error is None:
        success.append(ProviderResult(name, DeliveryState.ACCEPTED, latency))
        outcome = HookResult(delivered=True)
        for hook in reverse:
            try:
                hook.after(per_provider, outcome, hints)
            except Exception:
                _log_hook_failure("after")
    else:
        failed.append(ProviderResult(name, DeliveryState.FAILED, latency, error))
        outcome = HookResult(delivered=False, error=error)
        for hook in reverse:
            try:
                hook.error(per_provider, error, hints)
            except Exception:
                _log_hook_failure("error")
    for hook in reverse:
        try:
            hook.finally_(per_provider, outcome, hints)
        except Exception:
            _log_hook_failure("finally_")


def _with_provider(hc: HookContext, name: str) -> HookContext:
    return HookContext(
        operation=hc.operation,
        event_name=hc.event_name,
        context=hc.context,
        message=hc.message,
        provider=name,
    )


def _apply_override(
    env: EventEnvelope,
    operation: Operation,
    overrides: Mapping[str, ProviderOverride] | None,
    dest: str,
    type_name: str,
) -> EventEnvelope:
    """The envelope a provider gets under the override for its destination name, else for
    its type name; ``env`` itself without one. A renamed property replaces one the event
    sends under the new name. ``env`` and its properties are not changed."""
    if not overrides:
        return env
    o = overrides.get(dest)
    if o is None:
        o = overrides.get(type_name)
    if o is None:
        return env
    out = env
    if o.event_name and operation == "track":
        out = replace(out, event_name=o.event_name)
    if o.property_map:
        out = replace(out, properties=_rename_properties(env.properties, o.property_map))
    return out


def _rename_properties(props: Mapping[str, Any], pm: Mapping[str, str]) -> dict[str, Any]:
    """Applies a property map: first the dotted paths, in sorted order, moving each field to
    a top-level property, then the plain renames."""
    work: dict[str, Any] = dict(props)
    moved: dict[str, Any] = {}
    for path in sorted(k for k in pm if "." in k):
        found, value = _take_path(work, path.split("."))
        if found:
            moved[pm[path]] = value
    out = {k: v for k, v in work.items() if k not in pm}
    out.update({pm[k]: v for k, v in work.items() if k in pm})
    out.update(moved)
    return out


def _take_path(m: dict[str, Any], path: list[str]) -> tuple[bool, Any]:
    """Removes the value at ``path`` from ``m`` and returns it. Each object on the path is
    copied before it is changed, so the caller's are not, and an object left empty is removed
    from its parent. Returns ``(False, None)``, changing nothing, when an object on the path
    is missing or isn't a mapping, or the field isn't there."""
    key = path[0]
    if len(path) == 1:
        if key not in m:
            return False, None
        return True, m.pop(key)
    child = m.get(key)
    if not isinstance(child, Mapping):
        return False, None
    cp: dict[str, Any] = dict(child)
    found, value = _take_path(cp, path[1:])
    if not found:
        return False, None
    if cp:
        m[key] = cp
    else:
        del m[key]
    return True, value


def _resolve_collisions(env: EventEnvelope, options: TrackOptions | None) -> EventEnvelope:
    """``env`` with each property that is also a context attribute set to the value the
    call's property priority picks."""
    priority = options.property_priority if options is not None else None
    if priority is None or priority is PropertyPriority.EVENT_WINS:
        return env
    attrs = env.context.attributes
    props = {
        k: (attrs[k] if priority is PropertyPriority.CONTEXT_WINS else _deep_merge(attrs[k], v))
        if k in attrs
        else v
        for k, v in env.properties.items()
    }
    return replace(env, properties=props)


def _deep_merge(base: object, top: object) -> object:
    """Merges two mappings key by key, recursively, ``top`` winning on conflicts. When either
    isn't a mapping, ``top`` wins."""
    if not isinstance(base, Mapping) or not isinstance(top, Mapping):
        return top
    out = dict(base)
    for k, v in top.items():
        out[k] = _deep_merge(out[k], v) if k in out else v
    return out


def _provider_name(p: Provider) -> str:
    try:
        return p.metadata().name
    except Exception:
        return type(p).__name__


def _log_hook_failure(stage: str) -> None:
    # after/error/finally can't change the outcome: a hook that raises is logged, and the
    # remaining hooks still run. Called from an except block, so the traceback is logged.
    logger.exception("event-spec: hook %s stage raised; ignoring", stage)


_STRING_FIELDS = {
    "ip_address": "ip_address",
    "ip": "ip_address",
    "user_agent": "user_agent",
    "locale": "locale",
    "timezone": "timezone",
}
_MAP_FIELDS = frozenset({"library", "app", "device", "os", "network", "screen"})


def build_message_context(ctx: AnalyticsContext) -> MessageContext:
    """Promotes known attributes to the typed ``MessageContext`` fields; the rest, and known
    keys with an unexpected value type, go to ``extra``. Matches the Go runtime."""
    strings: dict[str, str] = {}
    maps: dict[str, Mapping[str, object]] = {}
    extra: dict[str, object] = {}
    for key, value in ctx.attributes.items():
        if key in _STRING_FIELDS and isinstance(value, str):
            strings[_STRING_FIELDS[key]] = value
        elif key in _MAP_FIELDS and isinstance(value, Mapping):
            maps[key] = value
        else:
            extra[key] = value
    return MessageContext(
        library=maps.get("library"),
        app=maps.get("app"),
        device=maps.get("device"),
        os=maps.get("os"),
        network=maps.get("network"),
        screen=maps.get("screen"),
        locale=strings.get("locale", ""),
        timezone=strings.get("timezone", ""),
        user_agent=strings.get("user_agent", ""),
        ip_address=strings.get("ip_address", ""),
        extra=extra,
    )


# ── global API ─────────────────────────────────────────────────────────────


class _GlobalState:
    """Level-1 context and api-level hooks, shared by every client, plus the default
    client used by the module-level functions."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._context = AnalyticsContext()
        self._hooks: list[Hook] = []
        self.client = Client()

    def context(self) -> AnalyticsContext:
        with self._lock:
            return self._context

    def set_context(self, ctx: AnalyticsContext) -> None:
        with self._lock:
            self._context = ctx

    def hooks(self) -> list[Hook]:
        with self._lock:
            return list(self._hooks)

    def add_hooks(self, hooks: Iterable[Hook]) -> None:
        with self._lock:
            self._hooks.extend(hooks)

    def reset(self) -> None:
        with self._lock:
            self._context = AnalyticsContext()
            self._hooks = []
            self.client = Client()


_global_state = _GlobalState()


def set_global_providers(*providers: Provider) -> None:
    """Replaces the providers of the default client used by :func:`track`."""
    _global_state.client.set_providers(*providers)


def add_global_provider(provider: Provider) -> None:
    _global_state.client.add_provider(provider)


def set_global_context(context: AnalyticsContext) -> None:
    """Sets the level-1 context. It applies to every client, not only the default one."""
    _global_state.set_context(context)


def add_global_hooks(*hooks: Hook) -> None:
    """Adds api-level hooks. They run first, for every client."""
    _global_state.add_hooks(hooks)


def track(event: Event, options: TrackOptions | None = None) -> None:
    """Tracks ``event`` with the default client."""
    _global_state.client.track(event, options)


def flush() -> None:
    _global_state.client.flush()


def shutdown() -> None:
    """Flushes and shuts down the default client's providers."""
    _global_state.client.shutdown()


def _call_status(options: TrackOptions | None) -> EventStatus:
    """The status of an identify, group, page or alias call: ``options.status``, else active."""
    if options is not None and options.status is not None:
        return options.status
    return EventStatus.ACTIVE
