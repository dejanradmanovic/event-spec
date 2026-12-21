/// A provider that accepts every call and discards it.
///
/// Use it as a safe default when analytics is disabled, in local development, or in tests that
/// only exercise hooks.
public struct NoopProvider: Provider {
  public let metadata = ProviderMetadata(name: "noop", version: "0.1.0")

  public init() {}

  public func track(_ message: TrackMessage) async throws {}
  public func identify(_ message: IdentifyMessage) async throws {}
  public func group(_ message: GroupMessage) async throws {}
  public func page(_ message: PageMessage) async throws {}
  public func alias(_ message: AliasMessage) async throws {}
  public func flush() async throws {}
  public func shutdown() async throws {}
}
