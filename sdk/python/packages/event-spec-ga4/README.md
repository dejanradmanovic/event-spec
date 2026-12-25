# event-spec-ga4

Google Analytics 4 provider for the [event-spec](https://event-spec.io) Python runtime. It sends
track and page calls to a GA4 web or app data stream through the Measurement Protocol, keeps
identify traits as user properties for the user's later events, and batches, retries and
rate-limits, using only the standard library.

```python
from event_spec import Client, SecretType
from event_spec_ga4 import GA4Config, GA4Provider

ga4 = GA4Provider(
    GA4Config(
        api_key="GA4_API_SECRET",
        secret_type=SecretType.ENV_VAR,
        measurement_id="G-XXXXXXXXXX",
    )
)
client = Client(providers=[ga4])
```

See the [GA4 provider documentation](https://event-spec.io/docs/providers/ga4).
