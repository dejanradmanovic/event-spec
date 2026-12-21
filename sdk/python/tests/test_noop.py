from __future__ import annotations

from event_spec import Client, Event, NoopProvider, Provider


def test_satisfies_the_provider_protocol() -> None:
    assert isinstance(NoopProvider(), Provider)


def test_reports_every_capability_under_the_name_noop() -> None:
    meta = NoopProvider().metadata()
    assert meta.name == "noop"
    caps = meta.capabilities
    assert all((caps.track, caps.identify, caps.group, caps.page, caps.alias))
    assert list(NoopProvider().hooks()) == []


def test_accepts_every_operation_through_a_client() -> None:
    client = Client([NoopProvider()])
    result = client.track_detailed(Event("Order Completed", {"total": 1}))
    assert result.failed == []
    assert [r.provider_name for r in result.success] == ["noop"]
    client.identify("u1", {"plan": "pro"})
    client.group("g1")
    client.page("Home")
    client.alias("u1", "anon")
    client.flush()
    client.shutdown()
