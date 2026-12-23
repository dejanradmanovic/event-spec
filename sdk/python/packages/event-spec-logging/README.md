# event-spec-logging

The logging hook for the [event-spec](https://event-spec.io) Python runtime. It writes a
structured log line for every analytics call and for each provider's outcome, through the
standard library's `logging` module, with the same field names as every other event-spec SDK.

```python
import logging

from event_spec import Client
from event_spec_logging import LoggingHook

client = Client(providers=[provider], hooks=[LoggingHook(logging.getLogger("analytics"))])
```

Only property names are logged unless `property_values=True`. See the
[logging hook documentation](https://event-spec.io/docs/hooks/logging).
