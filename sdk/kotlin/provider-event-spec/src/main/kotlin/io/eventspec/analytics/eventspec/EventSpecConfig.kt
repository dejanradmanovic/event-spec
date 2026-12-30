package io.eventspec.analytics.eventspec

import io.eventspec.analytics.EventStore
import io.eventspec.analytics.ProviderConfig

// EventSpecConfig composes the shared ProviderConfig with event-spec server fields.
data class EventSpecConfig(
    val baseUrl: String,
    val apiKey: String,
    val source: String,
    val providerConfig: ProviderConfig = ProviderConfig(),
    // Keeps the events that couldn't be sent, to send them later. Without one, which is right for
    // a server, they are lost. An Android app gets it from io.event-spec:kotlin-android.
    val eventStore: EventStore? = null,
)
