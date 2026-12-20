import Testing

@testable import EventSpecAnalytics

struct SamplingTests {
  /// Computed with Go's `hash/fnv` New32a, the reference every SDK must match.
  static let vector: [(id: String, hash: UInt32, keepAtHalf: Bool, keepAtQuarter: Bool)] = [
    ("", 0x811C_9DC5, false, false),
    ("user-1", 0xF553_7974, false, false),
    ("user-42", 0x0260_73AB, true, true),
    ("alice@example.com", 0x94A4_B546, false, false),
    ("ünïcödé-用户", 0x22DB_78C1, true, true),
    ("🚀", 0x7FA7_8ADA, true, false),
  ]

  private func context(userId: String) -> HookContext {
    HookContext(
      operation: .track,
      eventName: "E",
      context: AnalyticsContext(userId: userId),
      message: EventEnvelope(eventName: "E"))
  }

  private func kept(_ hook: SamplingHook, userId: String = "u") async -> Bool {
    do {
      _ = try await hook.before(context(userId: userId), hints: [:])
      return true
    } catch is SampledError {
      return false
    } catch {
      Issue.record("unexpected error \(error)")
      return false
    }
  }

  @Test func fnv1a32MatchesGo() {
    for entry in Self.vector {
      #expect(fnv1a32(entry.id) == entry.hash, "hash of \(entry.id)")
    }
  }

  @Test func userIdHashDecisionMatchesGo() async {
    for entry in Self.vector {
      let half = SamplingHook { _ in SamplingPolicy(strategy: .userIdHash, rate: 0.5) }
      let quarter = SamplingHook { _ in SamplingPolicy(strategy: .userIdHash, rate: 0.25) }
      #expect(await kept(half, userId: entry.id) == entry.keepAtHalf, "\(entry.id) at 0.5")
      #expect(await kept(quarter, userId: entry.id) == entry.keepAtQuarter, "\(entry.id) at 0.25")
    }
  }

  @Test func zeroRateDropsAllAndFullRateKeepsAll() async {
    let none = SamplingHook { _ in SamplingPolicy(strategy: .userIdHash, rate: 0) }
    let all = SamplingHook { _ in SamplingPolicy(strategy: .userIdHash, rate: 1) }
    for i in 0..<100 {
      #expect(await kept(none, userId: "user-\(i)") == false)
      #expect(await kept(all, userId: "user-\(i)") == true)
    }
  }

  @Test func noneStrategyAndMissingPolicyPassThrough() async {
    #expect(await kept(SamplingHook { _ in SamplingPolicy(strategy: .none, rate: 0) }))
    #expect(await kept(SamplingHook { _ in nil }))
  }

  @Test func randomStrategyComparesTheDrawAgainstTheRate() async {
    let policy: SamplingHook.Lookup = { _ in SamplingPolicy(strategy: .random, rate: 0.1) }
    #expect(await kept(SamplingHook(lookup: policy, random: { 0.05 })))
    #expect(await kept(SamplingHook(lookup: policy, random: { 0.1 })) == false)
  }

  @Test func randomStrategyDistribution() async {
    let hook = SamplingHook { _ in SamplingPolicy(strategy: .random, rate: 0.1) }
    var keptCount = 0
    for _ in 0..<10_000 where await kept(hook) { keptCount += 1 }
    #expect((800...1200).contains(keptCount))
  }
}
