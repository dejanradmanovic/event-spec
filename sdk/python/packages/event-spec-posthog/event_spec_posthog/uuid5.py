"""The UUIDs PostHog deduplicates events by."""

from __future__ import annotations

import re
import uuid

_UUID = re.compile(r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")


def event_uuid(message_id: str) -> str:
    """A message ID that is a UUID is used as is, in lowercase; any other is turned into a
    UUID version 5 in the URL namespace, so every SDK and every retry sends the same one. A
    call without a message ID gets a random UUID."""
    if not message_id:
        return str(uuid.uuid4())
    if _UUID.match(message_id):
        return message_id.lower()
    return str(uuid.uuid5(uuid.NAMESPACE_URL, message_id))
