/// An error a `before` hook throws to drop an event on purpose, such as for a missing consent,
/// bot traffic or a test account. A dropped call is not a failure: `track` returns normally, the
/// `DispatchResult` reports the drop and its reason, no provider is called, and `complete` hooks
/// receive the error. Throw any other error from `before` to cancel the event with an error the
/// caller sees.
///
/// `EventDroppedError` is the ready-made one; `SampledError` conforms too.
public protocol DropError: Error {
  /// Why the event was dropped, such as `"no consent"`. May be empty.
  var reason: String { get }
}

/// The error a `before` hook throws to drop the event, with the reason:
///
/// ```swift
/// throw EventDroppedError(reason: "no consent")
/// ```
public struct EventDroppedError: DropError, Equatable, CustomStringConvertible {
  public let reason: String

  public init(reason: String = "") {
    self.reason = reason
  }

  /// `event dropped`, followed by `: <reason>` when there is one.
  public var description: String {
    reason.isEmpty ? "event dropped" : "event dropped: \(reason)"
  }
}
