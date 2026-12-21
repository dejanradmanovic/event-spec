# event-spec-provider

The event-spec server provider for the [event-spec](https://event-spec.io) Python runtime.
It forwards every analytics call to an event-spec server, which runs validation, sampling
and delivery to your analytics providers. It uses only the standard library.

```python
from event_spec import Client
from event_spec_provider import EventSpecConfig, EventSpecProvider

client = Client(
    providers=[
        EventSpecProvider(
            EventSpecConfig(base_url="https://events.example.com", api_key="...", source="api")
        )
    ]
)
```

See the [event-spec provider documentation](https://event-spec.io/docs/providers/event-spec).
