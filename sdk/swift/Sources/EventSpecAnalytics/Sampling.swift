public enum SamplingStrategy: String, Sendable {
  case userIdHash = "user_id_hash"
  case random
  case none
}

public struct SamplingPolicy: Sendable {
  public var strategy: SamplingStrategy
  /// Fraction of events to keep, from 0 to 1.
  public var rate: Double

  public init(strategy: SamplingStrategy, rate: Double) {
    self.strategy = strategy
    self.rate = rate
  }
}

/// Thrown by `SamplingHook` when the policy drops an event. It is a `DropError`, so the client
/// treats it as a drop, not a failure: `track` returns normally and the `DispatchResult` reports
/// the drop, with the reason `"sampling policy"`.
public struct SampledError: DropError, Equatable {
  public let eventName: String

  /// Always `"sampling policy"`.
  public var reason: String { "sampling policy" }
}

/// Applies the sampling policy declared for an event in the `before` stage. Sampled-out events
/// throw `SampledError`, which drops them; events without a policy pass through.
public struct SamplingHook: Hook {
  public typealias Lookup = @Sendable (_ eventName: String) -> SamplingPolicy?

  private let lookup: Lookup
  private let random: @Sendable () -> Double

  public init(lookup: @escaping Lookup) {
    self.init(lookup: lookup, random: { Double.random(in: 0..<1) })
  }

  init(lookup: @escaping Lookup, random: @escaping @Sendable () -> Double) {
    self.lookup = lookup
    self.random = random
  }

  public func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    guard let policy = lookup(hc.eventName) else { return nil }
    let keep: Bool
    switch policy.strategy {
    case .none: return nil
    case .userIdHash: keep = hashKeep(hc.context.userId, rate: policy.rate)
    case .random: keep = random() < policy.rate
    }
    if !keep { throw SampledError(eventName: hc.eventName) }
    return nil
  }
}

/// FNV-1a 32-bit over the UTF-8 bytes of `s`.
/// Matches Go's `hash/fnv` New32a implementation exactly, as do the TypeScript and Kotlin SDKs:
/// a user sampled in on one platform must be sampled in on all of them.
func fnv1a32(_ s: String) -> UInt32 {
  var h: UInt32 = 2_166_136_261
  for byte in s.utf8 {
    h ^= UInt32(byte)
    h = h &* 16_777_619
  }
  return h
}

func hashKeep(_ userId: String, rate: Double) -> Bool {
  Double(fnv1a32(userId)) / 4_294_967_296.0 < rate
}
