import Foundation

@testable import EventSpecAnalytics

final class Box<Value>: @unchecked Sendable {
  private let lock = NSLock()
  private var value: Value

  init(_ value: Value) { self.value = value }

  var current: Value {
    lock.lock()
    defer { lock.unlock() }
    return value
  }

  func update(_ body: (inout Value) -> Void) {
    lock.lock()
    defer { lock.unlock() }
    body(&value)
  }
}

/// Records every message it receives. Optionally fails, or rejects one operation as unsupported.
final class CaptureProvider: Provider, @unchecked Sendable {
  let metadata: ProviderMetadata
  let hooks: [any Hook]
  private let failWith: (any Error)?
  private let unsupported: AnalyticsOperation?

  let tracks = Box<[TrackMessage]>([])
  let identifies = Box<[IdentifyMessage]>([])
  let groups = Box<[GroupMessage]>([])
  let pages = Box<[PageMessage]>([])
  let aliases = Box<[AliasMessage]>([])
  let flushes = Box(0)
  let shutdowns = Box(0)

  init(
    name: String = "capture",
    hooks: [any Hook] = [],
    failWith: (any Error)? = nil,
    unsupported: AnalyticsOperation? = nil
  ) {
    self.metadata = ProviderMetadata(name: name, version: "0.0.0")
    self.hooks = hooks
    self.failWith = failWith
    self.unsupported = unsupported
  }

  private func check(_ op: AnalyticsOperation) throws {
    if let failWith { throw failWith }
    if unsupported == op { throw ProviderError.unsupportedOperation(op) }
  }

  func track(_ message: TrackMessage) async throws {
    try check(.track)
    tracks.update { $0.append(message) }
  }

  func identify(_ message: IdentifyMessage) async throws {
    try check(.identify)
    identifies.update { $0.append(message) }
  }

  func group(_ message: GroupMessage) async throws {
    try check(.group)
    groups.update { $0.append(message) }
  }

  func page(_ message: PageMessage) async throws {
    try check(.page)
    pages.update { $0.append(message) }
  }

  func alias(_ message: AliasMessage) async throws {
    try check(.alias)
    aliases.update { $0.append(message) }
  }

  func flush() async throws { flushes.update { $0 += 1 } }
  func shutdown() async throws { shutdowns.update { $0 += 1 } }
}

/// Appends "<label>.<stage>[:provider]" to a shared log for every stage it sees. With `only`,
/// it records only that event's calls: a global hook sees the calls of tests running at the
/// same time in other suites.
struct RecordingHook: Hook {
  let label: String
  let log: Box<[String]>
  var replace: (@Sendable (EventEnvelope) -> EventEnvelope)?
  var seen: Box<[HookContext]>?
  var only: String?

  init(
    _ label: String,
    log: Box<[String]>,
    seen: Box<[HookContext]>? = nil,
    only: String? = nil,
    replace: (@Sendable (EventEnvelope) -> EventEnvelope)? = nil
  ) {
    self.label = label
    self.log = log
    self.seen = seen
    self.only = only
    self.replace = replace
  }

  private func records(_ hc: HookContext) -> Bool { only == nil || hc.eventName == only }

  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    guard records(hc) else { return nil }
    log.update { $0.append("\(label).before") }
    seen?.update { $0.append(hc) }
    return replace?(hc.message)
  }

  func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws {
    guard records(hc) else { return }
    log.update { $0.append("\(label).after:\(hc.provider ?? "")") }
  }

  func error(_ hc: HookContext, error: any Error, hints: HookHints) {
    guard records(hc) else { return }
    log.update { $0.append("\(label).error:\(hc.provider ?? "")") }
  }

  func finally(_ hc: HookContext, result: HookResult, hints: HookHints) {
    guard records(hc) else { return }
    log.update { $0.append("\(label).finally:\(hc.provider ?? "")") }
  }
}

struct CancellingHook: Hook {
  struct Cancelled: Error {}

  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    throw Cancelled()
  }
}

struct Boom: Error, Equatable {}
