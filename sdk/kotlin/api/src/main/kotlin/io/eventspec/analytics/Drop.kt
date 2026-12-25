package io.eventspec.analytics

/**
 * Thrown by a `before` hook to drop an event on purpose, for example for a missing consent, bot
 * traffic or a test account. A dropped call is not a failure: no provider is called, every
 * `complete` stage receives this error, then `track`, `identify`, `group`, `page` and `alias`
 * return normally, and [Client.trackDetailed] returns a [DispatchResult] with
 * [DispatchResult.dropped] set and [reason] as its [DispatchResult.dropReason]. Throw any other
 * exception from `before` to cancel the call with an error instead.
 *
 * Subclass it for a drop of your own kind, as [SampledError] does.
 *
 * @param reason why the event was dropped; may be empty.
 */
open class EventDroppedError(val reason: String = "") :
    Exception(if (reason.isEmpty()) "event dropped" else "event dropped: $reason")
