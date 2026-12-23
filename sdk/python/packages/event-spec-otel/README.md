# event-spec-otel

The OpenTelemetry hook for the [event-spec](https://event-spec.io) Python runtime. It records a
span for every analytics call, a child of the current span, and a child span for each provider
it is sent to, with the same names and attributes as every other event-spec SDK.

```python
from event_spec import Client
from event_spec_otel import OtelHook

client = Client(providers=[provider], hooks=[OtelHook()])
```

It depends on `opentelemetry-api` only: spans are exported by your application's OpenTelemetry
SDK setup. See the [OpenTelemetry hook documentation](https://event-spec.io/docs/hooks/otel).
