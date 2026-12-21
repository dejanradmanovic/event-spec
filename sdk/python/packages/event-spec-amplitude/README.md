# event-spec-amplitude

[Amplitude](https://amplitude.com) provider for the
[event-spec](https://event-spec.io) Python runtime. It sends events through Amplitude's
batch HTTP API, using only the standard library.

```python
from event_spec import Client
from event_spec_amplitude import AmplitudeConfig, AmplitudeProvider

client = Client(providers=[AmplitudeProvider(AmplitudeConfig(api_key="..."))])
```

See the [Amplitude provider documentation](https://event-spec.io/docs/providers/amplitude).
