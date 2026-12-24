# event-spec-generic-http

Generic HTTP provider for the [event-spec](https://event-spec.io) Python runtime. It sends
analytics calls as JSON to endpoints you configure, with batching, retries and OAuth 2.0
access tokens, using only the standard library.

```python
from event_spec import Client
from event_spec_generic_http import GenericHttpConfig, GenericHttpProvider

collector = GenericHttpProvider(GenericHttpConfig(base_url="https://collector.internal/api"))
client = Client(providers=[collector])
```

See the [generic HTTP provider documentation](https://event-spec.io/docs/providers/generic-http).
