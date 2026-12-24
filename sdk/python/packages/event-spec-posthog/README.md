# event-spec-posthog

PostHog provider for the [event-spec](https://event-spec.io) Python runtime. It sends analytics
calls to PostHog's capture API, on PostHog Cloud or self-hosted, with batching and retries,
using only the standard library.

```python
from event_spec import Client
from event_spec_posthog import EU_HOST, PostHogConfig, PostHogProvider

posthog = PostHogProvider(PostHogConfig(api_key="phc_YOUR_PROJECT_API_KEY", host=EU_HOST))
client = Client(providers=[posthog])
```

See the [PostHog provider documentation](https://event-spec.io/docs/providers/posthog).
