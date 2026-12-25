import Foundation
import Testing

@testable import EventSpecAnalytics

/// One case of `hooks/testdata/drop_vectors.json`, shared by every SDK.
struct DropVector: Decodable, CustomTestStringConvertible {
  struct Expect: Decodable {
    let error: Bool
    let dropped: Bool
    let reason: String
    let beforeCalls: Int
    let providerCalls: Int

    enum CodingKeys: String, CodingKey {
      case error, dropped, reason
      case beforeCalls = "before_calls"
      case providerCalls = "provider_calls"
    }
  }

  let name: String
  let operation: String
  let hooks: [String]
  let expect: Expect

  var testDescription: String { name }

  static func load() throws -> [DropVector] {
    // sdk/swift/Tests/EventSpecAnalyticsTests/DropTests.swift → the repository root.
    let root = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
    let url = root.appendingPathComponent("hooks/testdata/drop_vectors.json")
    return try JSONDecoder().decode([DropVector].self, from: Data(contentsOf: url))
  }
}

/// Acts out one vector action in `before` — `pass`, `drop:<reason>` or `fail:<message>` — and
/// records what `complete` receives.
private struct ActingHook: Hook {
  struct Failed: Error, CustomStringConvertible {
    let description: String
  }

  let action: String
  let beforeCalls: Box<Int>
  let completed: Box<[(any Error)?]>

  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    beforeCalls.update { $0 += 1 }
    if action.hasPrefix("drop:") { throw EventDroppedError(reason: String(action.dropFirst(5))) }
    if action.hasPrefix("fail:") { throw Failed(description: String(action.dropFirst(5))) }
    return nil
  }

  func complete(_ hc: HookContext, error: (any Error)?) {
    completed.update { $0.append(error) }
  }
}

struct DropTests {
  @Test(arguments: try DropVector.load())
  func dropVector(_ vector: DropVector) async throws {
    let capture = CaptureProvider()
    let beforeCalls = Box(0)
    let completed = Box<[(any Error)?]>([])
    let hooks = vector.hooks.map {
      ActingHook(action: $0, beforeCalls: beforeCalls, completed: completed)
    }
    let client = Client(providers: [capture], hooks: hooks)

    var result: DispatchResult?
    var threw = false
    do {
      switch vector.operation {
      case "track": result = try await client.trackDetailed(Event(name: "Order Completed"))
      case "identify": result = try await client.identify(userId: "user-1")
      default: Issue.record("unknown operation \(vector.operation)")
      }
    } catch {
      threw = true
    }

    #expect(threw == vector.expect.error)
    if let result {
      #expect(result.dropped == vector.expect.dropped)
      #expect(result.dropReason == vector.expect.reason)
    }
    // Every hook whose before ran gets the same error in complete.
    let errors = completed.current
    #expect(errors.count == vector.expect.beforeCalls)
    let drop = errors.first.flatMap { $0 } as? any DropError
    #expect((drop != nil) == vector.expect.dropped)
    #expect((drop?.reason ?? "") == vector.expect.reason)
    #expect(beforeCalls.current == vector.expect.beforeCalls)
    let providerCalls = capture.tracks.current.count + capture.identifies.current.count
    #expect(providerCalls == vector.expect.providerCalls)
  }

  @Test func eventDroppedErrorDescribesItsReason() {
    #expect(String(describing: EventDroppedError()) == "event dropped")
    #expect(
      String(describing: EventDroppedError(reason: "no consent")) == "event dropped: no consent")
  }

  @Test func sampledErrorIsADropWithTheSamplingReason() {
    let error: any Error = SampledError(eventName: "E")
    #expect((error as? any DropError)?.reason == "sampling policy")
  }

  @Test func aDroppedTrackReturnsNormally() async throws {
    struct Dropper: Hook {
      func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
        throw EventDroppedError(reason: "bot traffic")
      }
    }
    let capture = CaptureProvider()
    try await Client(providers: [capture], hooks: [Dropper()]).track(Event(name: "E"))
    #expect(capture.tracks.current.isEmpty)
  }
}
