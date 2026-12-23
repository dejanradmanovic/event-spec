import Foundation
import Testing

@testable import EventSpecAnalytics

/// Names the scopes the current task runs in, as a tracing hook binds its span.
enum Scope {
  @TaskLocal static var names: [String] = []
}

/// Adds its name to the call's scope and to each provider's, and logs every stage with the scopes
/// it sees.
struct ScopedHook: ContextHook {
  let name: String
  let log: Box<[String]>

  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    log.update { $0.append("\(name) before \(Scope.names)") }
    return nil
  }

  func withCall<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
    try await Scope.$names.withValue(Scope.names + [name]) { try await body() }
  }

  func withProvider<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
    try await Scope.$names.withValue(Scope.names + ["\(name)/\(hc.provider ?? "")"]) {
      try await body()
    }
  }

  func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws {
    log.update { $0.append("\(name) after \(hc.provider ?? "") \(Scope.names)") }
  }

  func error(_ hc: HookContext, error: any Error, hints: HookHints) {
    log.update { $0.append("\(name) error \(hc.provider ?? "")") }
  }

  func complete(_ hc: HookContext, error: (any Error)?) {
    log.update { $0.append("\(name) complete \(error.map { "\(type(of: $0))" } ?? "nil")") }
  }
}

/// Records the scopes each track call runs in.
final class ScopeProvider: Provider, @unchecked Sendable {
  let metadata: ProviderMetadata
  let hooks: [any Hook] = []
  let seen = Box<[[String]]>([])

  init(_ name: String) { metadata = ProviderMetadata(name: name, version: "0.0.0") }

  func track(_ message: TrackMessage) async throws {
    let names = Scope.names
    seen.update { $0.append(names) }
  }
  func identify(_ message: IdentifyMessage) async throws {}
  func group(_ message: GroupMessage) async throws {}
  func page(_ message: PageMessage) async throws {}
  func alias(_ message: AliasMessage) async throws {}
  func flush() async throws {}
  func shutdown() async throws {}
}

// The optional withCall, withProvider and complete stages, which tracing hooks use to run a call
// with their span bound to a task-local.
// No global hooks or context: ClientTests owns the process-wide state.
@Suite struct HookStagesTests {

  @Test func theCallRunsInsideEachHooksWithCallAndProvidersInsideWithProvider() async throws {
    let log = Box<[String]>([])
    let provider = ScopeProvider("p")
    let client = Client(
      providers: [provider],
      hooks: [ScopedHook(name: "a", log: log), ScopedHook(name: "b", log: log)]
    )
    try await client.track(Event(name: "Clicked"))

    #expect(provider.seen.current == [["a", "b", "a/p", "b/p"]])
    #expect(
      log.current == [
        "a before []",
        "b before [\"a\"]",
        "b after p [\"a\", \"b\", \"a/p\", \"b/p\"]",
        "a after p [\"a\", \"b\", \"a/p\", \"b/p\"]",
        "b complete nil",
        "a complete nil",
      ])
  }

  @Test func eachProviderRunsInItsOwnWithProvider() async throws {
    let log = Box<[String]>([])
    let one = ScopeProvider("one")
    let two = ScopeProvider("two")
    let client = Client(providers: [one, two], hooks: [ScopedHook(name: "a", log: log)])
    try await client.track(Event(name: "Clicked"))
    #expect(one.seen.current == [["a", "a/one"]])
    #expect(two.seen.current == [["a", "a/two"]])
  }

  @Test func completeRunsAfterAProviderFailure() async throws {
    let log = Box<[String]>([])
    let client = Client(
      providers: [CaptureProvider(name: "failing", failWith: Boom())],
      hooks: [ScopedHook(name: "a", log: log)])
    _ = try await client.trackDetailed(Event(name: "Clicked"))
    #expect(log.current == ["a before []", "a error failing", "a complete nil"])
  }

  @Test func aCancelledCallCompletesTheHooksThatRanWithTheError() async throws {
    let log = Box<[String]>([])
    let capture = CaptureProvider()
    let client = Client(
      providers: [capture],
      hooks: [ScopedHook(name: "a", log: log), CancellingHook(), ScopedHook(name: "b", log: log)])
    await #expect(throws: CancellingHook.Cancelled.self) {
      try await client.track(Event(name: "Clicked"))
    }
    #expect(log.current == ["a before []", "a complete Cancelled"])
    #expect(capture.tracks.current.isEmpty)
  }

  /// Logs complete only: it is not a ContextHook, so the client doesn't wrap the call for it.
  struct Completing: Hook {
    let log: Box<[String]>
    func complete(_ hc: HookContext, error: (any Error)?) {
      log.update { $0.append("plain complete \(Scope.names)") }
    }
  }

  @Test func onlyContextHooksWrapTheCallAndCompleteRunsForEveryHook() async throws {
    let log = Box<[String]>([])
    let provider = ScopeProvider("p")
    let client = Client(
      providers: [provider], hooks: [Completing(log: log), ScopedHook(name: "a", log: log)])
    try await client.track(Event(name: "Clicked"))
    #expect(provider.seen.current == [["a", "a/p"]])
    #expect(log.current.suffix(2) == ["a complete nil", "plain complete [\"a\"]"])
  }

  @Test func completeRunsWithNoProviders() async throws {
    let log = Box<[String]>([])
    let client = Client(providers: [], hooks: [ScopedHook(name: "a", log: log)])
    _ = try await client.identify(userId: "user-1")
    #expect(log.current == ["a before []", "a complete nil"])
  }
}
