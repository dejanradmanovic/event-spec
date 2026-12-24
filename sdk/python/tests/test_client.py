from __future__ import annotations

import dataclasses
import logging

import pytest

import event_spec
from event_spec import (
    AnalyticsContext,
    BaseHook,
    Client,
    DeliveryState,
    Event,
    EventEnvelope,
    EventStatus,
    HookContext,
    HookHints,
    HookResult,
    Provider,
    SamplingHook,
    SamplingPolicy,
    SamplingStrategy,
    TrackOptions,
    UnsupportedOperationError,
)
from tests.conftest import CaptureProvider


class RecordingHook(BaseHook):
    def __init__(self, name: str, log: list[str]) -> None:
        self.name = name
        self.log = log

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        self.log.append(f"before:{self.name}")
        return None

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        self.log.append(f"after:{self.name}:{hc.provider}")

    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
        self.log.append(f"error:{self.name}:{hc.provider}")

    def finally_(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        self.log.append(f"finally:{self.name}:{hc.provider}")


def test_capture_provider_satisfies_the_protocol() -> None:
    assert isinstance(CaptureProvider(), Provider)


def test_track_delivers_message() -> None:
    p = CaptureProvider()
    Client([p]).track(Event("Order Completed", {"total": 9.99}))
    [msg] = p.tracks
    assert msg.event_name == "Order Completed"
    assert msg.properties == {"total": 9.99}
    assert len(msg.message_id) == 36
    assert msg.timestamp.tzinfo is not None


def test_codegen_call_surface() -> None:
    # The exact shape generated wrappers emit.
    p = CaptureProvider()
    client = Client([p])
    client.track(
        Event(name="Signup Started", status=EventStatus.ACTIVE, properties={"plan": "pro"}),
        options=TrackOptions(),
    )
    assert [m.event_name for m in p.tracks] == ["Signup Started"]


class TestDrafts:
    def test_draft_status_never_reaches_provider(self) -> None:
        p = CaptureProvider()
        result = Client([p]).track_detailed(Event("Beta", status=EventStatus.DRAFT))
        assert p.tracks == []
        assert result.dropped
        assert result.drop_reason == "draft"

    def test_noop_option_never_reaches_provider(self) -> None:
        p = CaptureProvider()
        Client([p]).track(Event("Beta", status=EventStatus.DRAFT), options=TrackOptions(noop=True))
        Client([p]).track(Event("Active"), options=TrackOptions(noop=True))
        assert p.tracks == []

    def test_draft_dispatch_enabled_reaches_provider(self) -> None:
        p = CaptureProvider()
        client = Client([p], allow_draft_dispatch=True)
        client.track(Event("Beta", status=EventStatus.DRAFT), options=TrackOptions(noop=True))
        assert [m.event_name for m in p.tracks] == ["Beta"]

    def test_draft_status_option_gates_identify_group_page_and_alias(self) -> None:
        draft = TrackOptions(status=EventStatus.DRAFT)

        def call_all(client: Client) -> None:
            client.identify("u1", {"plan": "pro"}, draft)
            client.group("g1", None, draft)
            client.page("Pricing", None, draft)
            client.alias("u1", "anon-1", draft)

        dropped = CaptureProvider()
        call_all(Client([dropped]))
        assert (dropped.identifies, dropped.groups, dropped.pages, dropped.aliases) == (
            [],
            [],
            [],
            [],
        )
        delivered = CaptureProvider()
        call_all(Client([delivered], allow_draft_dispatch=True))
        counts = [len(delivered.identifies), len(delivered.groups), len(delivered.pages)]
        assert [*counts, len(delivered.aliases)] == [1, 1, 1, 1]

    def test_draft_dispatch_keeps_noop_for_active_events(self) -> None:
        p = CaptureProvider()
        Client([p], allow_draft_dispatch=True).track(Event("A"), options=TrackOptions(noop=True))
        assert p.tracks == []

    def test_dropped_draft_runs_no_hooks(self) -> None:
        log: list[str] = []
        Client([CaptureProvider()], hooks=[RecordingHook("c", log)]).track(
            Event("Beta", status=EventStatus.DRAFT)
        )
        assert log == []


class TestEnvelope:
    def test_before_gets_copy_of_properties(self) -> None:
        caller_props = {"a": 1}
        seen: list[EventEnvelope] = []

        class Peek(BaseHook):
            def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
                seen.append(hc.message)
                return None

        Client([CaptureProvider()], hooks=[Peek()]).track(Event("E", caller_props))
        assert seen[0].properties == caller_props
        assert seen[0].properties is not caller_props

    def test_replacement_envelope_reaches_providers_and_later_hooks(self) -> None:
        later: list[str] = []

        class Rename(BaseHook):
            def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
                return dataclasses.replace(
                    hc.message,
                    event_name="Renamed",
                    properties={**hc.message.properties, "enriched": True},
                    context=AnalyticsContext(user_id="hooked"),
                )

        class Later(BaseHook):
            def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
                later.append(hc.event_name)
                later.append(hc.message.event_name)
                return None

        p = CaptureProvider()
        caller_props = {"a": 1}
        Client([p], hooks=[Rename(), Later()]).track(Event("Original", caller_props))
        [msg] = p.tracks
        assert msg.event_name == "Renamed"
        assert msg.properties == {"a": 1, "enriched": True}
        assert msg.user_id == "hooked"
        assert later == ["Renamed", "Renamed"]
        assert caller_props == {"a": 1}


class TestHookOrder:
    def test_before_once_then_reverse_per_provider(self) -> None:
        log: list[str] = []
        event_spec.add_global_hooks(RecordingHook("api", log))
        p1 = CaptureProvider("p1", provider_hooks=[RecordingHook("prov", log)])
        p2 = CaptureProvider("p2", fail_with=RuntimeError("down"))
        Client([p1, p2], hooks=[RecordingHook("client", log)]).track(Event("E"))
        assert log == [
            "before:api",
            "before:client",
            "before:prov",
            "after:prov:p1",
            "after:client:p1",
            "after:api:p1",
            "finally:prov:p1",
            "finally:client:p1",
            "finally:api:p1",
            "error:prov:p2",
            "error:client:p2",
            "error:api:p2",
            "finally:prov:p2",
            "finally:client:p2",
            "finally:api:p2",
        ]

    def test_before_raising_cancels_dispatch(self) -> None:
        class Reject(BaseHook):
            def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
                raise ValueError("nope")

        p = CaptureProvider()
        with pytest.raises(ValueError, match="nope"):
            Client([p], hooks=[Reject()]).track(Event("E"))
        assert p.tracks == []

    def test_sampled_out_event_is_dropped_not_raised(self) -> None:
        p = CaptureProvider()
        hook = SamplingHook(lambda _: SamplingPolicy(SamplingStrategy.RANDOM, 0.0))
        result = Client([p], hooks=[hook]).track_detailed(Event("E"))
        assert result.dropped
        assert "sampling" in result.drop_reason
        assert p.tracks == []

    def test_raising_after_hook_is_logged_and_others_still_run(
        self, caplog: pytest.LogCaptureFixture
    ) -> None:
        log: list[str] = []

        class Broken(BaseHook):
            def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
                raise RuntimeError("hook bug")

        client = Client([CaptureProvider()], hooks=[RecordingHook("first", log), Broken()])
        with caplog.at_level(logging.ERROR, logger="event_spec"):
            result = client.track_detailed(Event("E"))
        assert result.partial_success
        assert "after:first:capture" in log
        assert "hook after stage raised" in caplog.text

    def test_hints_reach_hooks(self) -> None:
        seen: list[object] = []

        class Peek(BaseHook):
            def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
                seen.append(hints.get("k"))
                return None

        Client([CaptureProvider()], hooks=[Peek()]).track(
            Event("E"), options=TrackOptions(hints={"k": "v"})
        )
        assert seen == ["v"]


class TestDispatchResult:
    def test_partial_failure(self) -> None:
        ok = CaptureProvider("ok")
        bad = CaptureProvider("bad", fail_with=UnsupportedOperationError("track", "bad"))
        result = Client([ok, bad]).track_detailed(Event("E"))
        assert [r.provider_name for r in result.success] == ["ok"]
        assert result.success[0].state is DeliveryState.ACCEPTED
        [failed] = result.failed
        assert failed.provider_name == "bad"
        assert failed.state is DeliveryState.FAILED
        assert isinstance(failed.error, UnsupportedOperationError)
        assert isinstance(failed.error, event_spec.EventSpecError)
        assert result.partial_success

    def test_provider_failure_does_not_raise_from_track(self) -> None:
        Client([CaptureProvider(fail_with=RuntimeError("down"))]).track(Event("E"))

    def test_no_providers(self) -> None:
        result = Client().track_detailed(Event("E"))
        assert not result.partial_success
        assert not result.dropped


class TestOperations:
    def test_identify_uses_context_user_id_when_set(self) -> None:
        p = CaptureProvider()
        client = Client([p])
        client.identify("u1", {"plan": "pro"})
        client.identify("u1", options=TrackOptions(context=AnalyticsContext(user_id="ctx")))
        assert [m.user_id for m in p.identifies] == ["u1", "ctx"]
        assert p.identifies[0].traits == {"plan": "pro"}

    def test_group_page_alias(self) -> None:
        p = CaptureProvider()
        client = Client([p], context=AnalyticsContext(user_id="u1", anonymous_id="anon"))
        client.group("g1", {"tier": "gold"})
        client.page("Home", {"path": "/"})
        client.alias("u1", "anon")
        assert p.groups[0].group_id == "g1"
        assert p.groups[0].traits == {"tier": "gold", "group_id": "g1"}
        assert p.groups[0].user_id == "u1"
        assert p.pages[0].name == "Home"
        assert p.pages[0].properties == {"path": "/", "name": "Home"}
        assert p.pages[0].anonymous_id == "anon"
        assert (p.aliases[0].user_id, p.aliases[0].previous_id) == ("u1", "anon")

    def test_flush_and_shutdown_reach_every_provider(self) -> None:
        a, b = CaptureProvider("a"), CaptureProvider("b")
        client = Client([a, b])
        client.flush()
        client.shutdown()
        assert (a.flushes, b.flushes, a.shutdowns, b.shutdowns) == (1, 1, 1, 1)

    def test_flush_errors_are_grouped(self) -> None:
        ok = CaptureProvider("ok")
        bad = CaptureProvider("bad", fail_with=RuntimeError("down"))
        with pytest.raises(ExceptionGroup) as info:
            Client([bad, ok]).flush()
        assert ok.flushes == 1
        [err] = info.value.exceptions
        assert "provider: bad" in (err.__notes__ or [])


class TestMessageContext:
    def test_known_attributes_are_promoted(self) -> None:
        p = CaptureProvider()
        attrs = {
            "ip": "1.2.3.4",
            "user_agent": "ua",
            "locale": "en-US",
            "timezone": "UTC",
            "app": {"version": "1.0"},
            "device": "not-a-map",
            "custom": 1,
        }
        Client([p], context=AnalyticsContext(attributes=attrs)).track(Event("E"))
        mc = p.tracks[0].context
        assert (mc.ip_address, mc.user_agent, mc.locale, mc.timezone) == (
            "1.2.3.4",
            "ua",
            "en-US",
            "UTC",
        )
        assert mc.app == {"version": "1.0"}
        assert mc.device is None
        assert mc.extra == {"device": "not-a-map", "custom": 1}


class TestGlobalApi:
    def test_module_track_uses_default_client(self) -> None:
        p = CaptureProvider()
        event_spec.set_global_providers(p)
        event_spec.track(Event("E"))
        event_spec.flush()
        event_spec.shutdown()
        assert len(p.tracks) == 1
        assert (p.flushes, p.shutdowns) == (1, 1)

    def test_global_context_applies_to_every_client(self) -> None:
        p = CaptureProvider()
        event_spec.set_global_context(AnalyticsContext(anonymous_id="g"))
        Client([p]).track(Event("E"))
        assert p.tracks[0].anonymous_id == "g"
