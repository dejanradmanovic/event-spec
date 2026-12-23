"""identify and alias give hooks the user they name when no context names one, as in Swift."""

from __future__ import annotations

from event_spec import (
    AnalyticsContext,
    BaseHook,
    Client,
    Event,
    EventEnvelope,
    HookContext,
    HookHints,
    HookResult,
)
from tests.conftest import CaptureProvider


class UserHook(BaseHook):
    """Records the user ID each stage sees."""

    def __init__(self) -> None:
        self.seen_before: list[str] = []
        self.seen_message: list[str] = []
        self.seen_after: list[str] = []

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        self.seen_before.append(hc.context.user_id)
        assert isinstance(hc.message, EventEnvelope)
        self.seen_message.append(hc.message.context.user_id)
        return None

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        self.seen_after.append(hc.context.user_id)


def test_identify_and_alias_give_hooks_the_identified_user() -> None:
    provider = CaptureProvider()
    hook = UserHook()
    client = Client(providers=[provider], hooks=[hook])

    client.identify("user-1", {"plan": "pro"})
    client.alias("user-2", "anon-1")
    client.track(Event("Clicked"))

    want = ["user-1", "user-2", ""]
    assert hook.seen_before == want
    assert hook.seen_message == want
    assert hook.seen_after == want
    assert provider.identifies[0].user_id == "user-1"
    assert provider.aliases[0].user_id == "user-2"


def test_an_ambient_user_is_kept() -> None:
    provider = CaptureProvider()
    hook = UserHook()
    client = Client(providers=[provider], hooks=[hook], context=AnalyticsContext(user_id="ambient"))

    client.identify("user-1")
    client.alias("user-2", "anon-1")

    assert hook.seen_before == ["ambient", "ambient"]
    # As before: identify sends the ambient user, alias the explicit one.
    assert provider.identifies[0].user_id == "ambient"
    assert provider.aliases[0].user_id == "user-2"
