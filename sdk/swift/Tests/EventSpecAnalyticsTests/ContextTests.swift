import Testing

@testable import EventSpecAnalytics

struct ContextTests {
  @Test func nonEmptyOverrideFieldsWin() {
    let merged = AnalyticsContext.merge(
      AnalyticsContext(userId: "base", anonymousId: "anon"),
      AnalyticsContext(userId: "over"))
    #expect(merged.userId == "over")
    #expect(merged.anonymousId == "anon")
  }

  @Test func attributesMergeKeyByKeyWithOverrideWinning() {
    let merged = AnalyticsContext.merge(
      AnalyticsContext(attributes: ["a": 1, "b": 1]),
      AnalyticsContext(attributes: ["b": 2, "c": 2]))
    #expect(merged.attributes["a"] as? Int == 1)
    #expect(merged.attributes["b"] as? Int == 2)
    #expect(merged.attributes["c"] as? Int == 2)
  }

  @Test func messageContextPromotesKnownKeysAndKeepsTheRestInExtra() {
    let ctx = MessageContext(attributes: [
      "ip_address": "1.2.3.4",
      "user_agent": "UA",
      "timezone": "UTC",
      "device": ["model": "x"] as [String: Any],
      "os": "not-a-dictionary",
      "custom": true,
    ])
    #expect(ctx.ipAddress == "1.2.3.4")
    #expect(ctx.userAgent == "UA")
    #expect(ctx.timezone == "UTC")
    #expect(ctx.device?["model"] as? String == "x")
    #expect(ctx.os == nil)
    #expect(ctx.extra?["os"] as? String == "not-a-dictionary")
    #expect(ctx.extra?["custom"] as? Bool == true)
  }

  @Test func emptyAttributesLeaveExtraNil() {
    #expect(MessageContext(attributes: [:]).extra == nil)
  }
}
