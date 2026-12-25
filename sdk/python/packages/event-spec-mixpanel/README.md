# event-spec-mixpanel

Mixpanel provider for the [event-spec](https://event-spec.io) Python runtime. It sends analytics
calls to Mixpanel's track, import and profile APIs, in apps and on servers, with batching and
retries, using only the standard library.

```python
from event_spec import Client
from event_spec_mixpanel import EU_HOST, MixpanelConfig, MixpanelProvider

mixpanel = MixpanelProvider(MixpanelConfig(api_key="YOUR_PROJECT_TOKEN", host=EU_HOST))
client = Client(providers=[mixpanel])
```

See the [Mixpanel provider documentation](https://event-spec.io/docs/providers/mixpanel).
