# event-spec-segment

Segment provider for the [event-spec](https://event-spec.io) Python runtime. It sends track,
identify, group, page and alias calls to Segment's HTTP Tracking API, in the US or EU region,
with batching and retries, using only the standard library.

```python
from event_spec import Client
from event_spec_segment import EU_HOST, SegmentConfig, SegmentProvider

segment = SegmentProvider(SegmentConfig(api_key="YOUR_WRITE_KEY", host=EU_HOST))
client = Client(providers=[segment])
```

See the [Segment provider documentation](https://event-spec.io/docs/providers/segment).
