import EventSpecAnalytics
import Testing

struct NoopProviderTests {
  @Test func reportsEveryCapabilityUnderTheNameNoop() {
    let provider = NoopProvider()
    #expect(provider.metadata.name == "noop")
    #expect(provider.metadata.capabilities == ProviderCapabilities())
    #expect(provider.hooks.isEmpty)
  }

  @Test func acceptsEveryOperationThroughAClient() async throws {
    let client = Client(providers: [NoopProvider()])
    let result = try await client.trackDetailed(
      Event(name: "Order Completed", properties: ["total": 1]))
    #expect(result.failed.isEmpty)
    #expect(result.success.map(\.providerName) == ["noop"])
    _ = try await client.identify(userId: "u1", traits: ["plan": "pro"])
    _ = try await client.group(groupId: "g1")
    _ = try await client.page(name: "Home")
    _ = try await client.alias(userId: "u1", previousId: "anon")
    try await client.flush()
    try await client.shutdown()
  }
}
