# event-spec-rudderstack

RudderStack provider for the [event-spec](https://event-spec.io) Python runtime. It sends track,
identify, group, page and alias calls to the HTTP API of a RudderStack data plane, Cloud or
self-hosted, with batching and retries, using only the standard library.

```python
from event_spec import Client
from event_spec_rudderstack import RudderStackConfig, RudderStackProvider

rudderstack = RudderStackProvider(
    RudderStackConfig(
        api_key="YOUR_WRITE_KEY",
        data_plane_url="https://yourcompany.dataplane.rudderstack.com",
    )
)
client = Client(providers=[rudderstack])
```

See the [RudderStack provider documentation](https://event-spec.io/docs/providers/rudderstack).
