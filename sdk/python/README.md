# event-spec (Python)

Python runtime for [event-spec](https://event-spec.io): define analytics events once in YAML,
generate typed wrappers, and send them to any analytics provider.

This package is the core runtime: the `Client`, the `Provider` and `Hook` protocols, context
merging, an event queue for providers, and the built-in `SamplingHook` and `ValidationHook`.
It has no runtime dependencies. Vendor providers are separate distributions.

```python
from event_spec import Client, Event

client = Client(providers=[my_provider])
client.track(Event("Product Viewed", {"product_id": "SKU-123", "price": 9.99}))
client.shutdown()
```

See the [Python SDK documentation](https://event-spec.io/docs/sdks/python).
