import Foundation
import Testing

@testable import EventSpecAnalytics

// Serialized: these tests share the process-wide global context and hooks.
@Suite(.serialized)
struct ClientTests {
  init() { resetGlobalState() }

  // MARK: - Track

  @Test func trackDeliversPropertiesAndDropsUnsetOptionals() async throws {
    let capture = CaptureProvider()
    let client = Client(providers: [capture])
    let currency: String? = nil

    try await client.track(
      Event(name: "Product Viewed", properties: ["product_id": "p1", "currency": currency]))

    let msg = try #require(capture.tracks.current.first)
    #expect(msg.eventName == "Product Viewed")
    #expect(msg.properties["product_id"] as? String == "p1")
    #expect(msg.properties.keys.contains("currency") == false)
    #expect(!msg.messageId.isEmpty)
  }

  @Test func beforeReceivesPropertiesAndItsReplacementReachesProviders() async throws {
    let capture = CaptureProvider()
    let seen = Box<[HookContext]>([])
    let rename = RecordingHook("r", log: Box([]), seen: seen) { env in
      var env = env
      env.eventName = "Renamed"
      env.properties["added"] = true
      env.properties.removeValue(forKey: "secret")
      return env
    }
    let observer = RecordingHook("o", log: Box([]), seen: seen)
    let client = Client(providers: [capture], hooks: [rename, observer])

    try await client.track(Event(name: "Original", properties: ["secret": "s", "keep": 1]))

    let first = try #require(seen.current.first)
    #expect(first.message.properties["secret"] as? String == "s")
    #expect(first.message.properties["keep"] as? Int == 1)

    let second = seen.current[1]
    #expect(second.eventName == "Renamed")
    #expect(second.message.properties["added"] as? Bool == true)

    let msg = try #require(capture.tracks.current.first)
    #expect(msg.eventName == "Renamed")
    #expect(msg.properties["added"] as? Bool == true)
    #expect(msg.properties["secret"] == nil)
    #expect(msg.properties["keep"] as? Int == 1)
  }

  @Test func hookMutationDoesNotReachCallersProperties() async throws {
    let capture = CaptureProvider()
    let mutate = RecordingHook("m", log: Box([])) { env in
      var env = env
      env.properties["k"] = "changed"
      return env
    }
    let client = Client(providers: [capture], hooks: [mutate])
    let props: [String: Any?] = ["k": "original"]
    let event = Event(name: "E", properties: props)

    try await client.track(event)

    #expect(props["k"] as? String == "original")
    #expect(event.properties["k"] as? String == "original")
    #expect(capture.tracks.current.first?.properties["k"] as? String == "changed")
  }

  // MARK: - Draft and noop

  @Test func draftEventDoesNotReachProvidersOrHooks() async throws {
    let capture = CaptureProvider()
    let log = Box<[String]>([])
    let client = Client(providers: [capture], hooks: [RecordingHook("h", log: log)])

    let result = try await client.trackDetailed(Event(name: "Wishlist Shared", status: .draft))

    #expect(capture.tracks.current.isEmpty)
    #expect(log.current.isEmpty)
    #expect(result.success.isEmpty && result.failed.isEmpty)
  }

  @Test func draftEventIsDeliveredWhenDraftDispatchIsAllowed() async throws {
    let capture = CaptureProvider()
    let client = Client(providers: [capture], allowDraftDispatch: true)

    try await client.track(Event(name: "Wishlist Shared", status: .draft))

    #expect(capture.tracks.current.count == 1)
  }

  @Test func draftStatusOptionGatesIdentifyGroupPageAndAlias() async throws {
    let draft = TrackOptions(status: .draft)
    func callAll(_ client: Client) async throws {
      try await client.identify(userId: "u1", traits: ["plan": "pro"], options: draft)
      try await client.group(groupId: "g1", options: draft)
      try await client.page(name: "Pricing", options: draft)
      try await client.alias(userId: "u1", previousId: "anon-1", options: draft)
    }

    let dropped = CaptureProvider()
    try await callAll(Client(providers: [dropped]))
    #expect(dropped.identifies.current.isEmpty && dropped.groups.current.isEmpty)
    #expect(dropped.pages.current.isEmpty && dropped.aliases.current.isEmpty)

    let delivered = CaptureProvider()
    try await callAll(Client(providers: [delivered], allowDraftDispatch: true))
    #expect(delivered.identifies.current.count == 1 && delivered.groups.current.count == 1)
    #expect(delivered.pages.current.count == 1 && delivered.aliases.current.count == 1)
  }

  @Test func noopOptionDropsEvenWhenDraftDispatchIsAllowed() async throws {
    let capture = CaptureProvider()
    let client = Client(providers: [capture], allowDraftDispatch: true)

    try await client.track(Event(name: "E"), options: TrackOptions(noop: true))

    #expect(capture.tracks.current.isEmpty)
  }

  @Test func noopDraftIsDroppedEvenWhenDraftDispatchIsAllowed() async throws {
    let capture = CaptureProvider()
    let log = Box<[String]>([])
    let client = Client(
      providers: [capture], hooks: [RecordingHook("h", log: log)], allowDraftDispatch: true)

    try await client.track(Event(name: "E", status: .draft), options: TrackOptions(noop: true))

    #expect(capture.tracks.current.isEmpty)
    #expect(log.current.isEmpty)
  }

  // MARK: - Hook ordering

  @Test func beforeRunsOnceAndOtherStagesRunPerProviderInReverseOrder() async throws {
    let log = Box<[String]>([])
    let a = CaptureProvider(name: "a", hooks: [RecordingHook("pa", log: log)])
    let b = CaptureProvider(name: "b")
    addGlobalHooks(RecordingHook("global", log: log, only: "Hook Ordering"))
    let client = Client(providers: [a, b], hooks: [RecordingHook("client", log: log)])

    try await client.track(Event(name: "Hook Ordering"))

    let entries = log.current
    #expect(entries.prefix(3) == ["global.before", "client.before", "pa.before"])
    #expect(entries.filter { $0.hasSuffix(".before") }.count == 3)
    for provider in ["a", "b"] {
      let mine = entries.filter { $0.hasSuffix(":\(provider)") }
      #expect(
        mine == [
          "pa.after:\(provider)", "client.after:\(provider)", "global.after:\(provider)",
          "pa.finally:\(provider)", "client.finally:\(provider)", "global.finally:\(provider)",
        ])
    }
  }

  @Test func providerFailureRunsErrorAndFinallyAndIsReported() async throws {
    let log = Box<[String]>([])
    let ok = CaptureProvider(name: "ok")
    let bad = CaptureProvider(name: "bad", failWith: Boom())
    let client = Client(providers: [ok, bad], hooks: [RecordingHook("h", log: log)])

    let result = try await client.trackDetailed(Event(name: "E"))

    #expect(result.partialSuccess)
    #expect(result.success.map(\.providerName) == ["ok"])
    #expect(result.failed.map(\.providerName) == ["bad"])
    #expect(result.failed.first?.state == .failed)
    #expect(result.failed.first?.error is Boom)
    #expect(log.current.contains("h.error:bad"))
    #expect(log.current.contains("h.finally:bad"))
    #expect(!log.current.contains("h.after:bad"))
  }

  @Test func unsupportedOperationIsReportedNotSilent() async throws {
    let capture = CaptureProvider(unsupported: .page)
    let client = Client(providers: [capture])

    let result = try await client.page(name: "Home")

    #expect(result.success.isEmpty)
    let error = try #require(result.failed.first?.error as? ProviderError)
    #expect(error == .unsupportedOperation(.page))
  }

  @Test func throwingBeforeHookCancelsForEveryProvider() async throws {
    let a = CaptureProvider(name: "a")
    let b = CaptureProvider(name: "b")
    let client = Client(providers: [a, b], hooks: [CancellingHook()])

    await #expect(throws: CancellingHook.Cancelled.self) {
      try await client.track(Event(name: "E"))
    }
    #expect(a.tracks.current.isEmpty && b.tracks.current.isEmpty)
  }

  // MARK: - Context chain

  private func userId(
    global: String = "",
    taskTransaction: String = "",
    clientTransaction: String = "",
    client clientLevel: String = "",
    invocation: String = ""
  ) async throws -> String {
    resetGlobalState()
    setGlobalContext(AnalyticsContext(userId: global))
    let capture = CaptureProvider()
    var client = Client(providers: [capture], context: AnalyticsContext(userId: clientLevel))
    if !clientTransaction.isEmpty {
      client = client.withTransaction(AnalyticsContext(userId: clientTransaction))
    }
    let options = TrackOptions(contextOverride: AnalyticsContext(userId: invocation))
    let send = { [client] in try await client.track(Event(name: "E"), options: options) }
    if taskTransaction.isEmpty {
      try await send()
    } else {
      try await AnalyticsContext.withTransaction(AnalyticsContext(userId: taskTransaction)) {
        try await send()
      }
    }
    return try #require(capture.tracks.current.first).userId
  }

  @Test func globalContextIsTheBase() async throws {
    #expect(try await userId(global: "g") == "g")
  }

  @Test func taskTransactionOverridesGlobal() async throws {
    #expect(try await userId(global: "g", taskTransaction: "t") == "t")
  }

  @Test func clientTransactionOverridesTaskTransaction() async throws {
    #expect(try await userId(global: "g", taskTransaction: "t", clientTransaction: "w") == "w")
  }

  @Test func clientContextOverridesTransaction() async throws {
    #expect(
      try await userId(global: "g", taskTransaction: "t", clientTransaction: "w", client: "c")
        == "c")
  }

  @Test func invocationOverridesEverything() async throws {
    #expect(
      try await userId(
        global: "g", taskTransaction: "t", clientTransaction: "w", client: "c", invocation: "i")
        == "i")
  }

  @Test func attributesMergeAcrossLevelsAndPromoteToMessageContext() async throws {
    setGlobalContext(AnalyticsContext(attributes: ["locale": "en", "build": 1]))
    let capture = CaptureProvider()
    let client = Client(
      providers: [capture],
      context: AnalyticsContext(attributes: ["build": 2, "app": ["name": "demo"]]))

    try await client.track(
      Event(name: "E"),
      options: TrackOptions(contextOverride: AnalyticsContext(attributes: ["ip": "1.2.3.4"])))

    let ctx = try #require(capture.tracks.current.first).context
    #expect(ctx.locale == "en")
    #expect(ctx.ipAddress == "1.2.3.4")
    #expect(ctx.app?["name"] as? String == "demo")
    #expect(ctx.extra?["build"] as? Int == 2)
  }

  @Test func taskTransactionDoesNotLeakBetweenConcurrentTasks() async throws {
    let capture = CaptureProvider()
    let client = Client(providers: [capture])

    try await withThrowingTaskGroup(of: Void.self) { group in
      for i in 0..<20 {
        group.addTask {
          try await AnalyticsContext.withTransaction(AnalyticsContext(userId: "u\(i)")) {
            try await Task.sleep(nanoseconds: UInt64.random(in: 0..<2_000_000))
            try await client.track(Event(name: "E", properties: ["i": i]))
          }
        }
      }
      try await group.waitForAll()
    }

    let tracks = capture.tracks.current
    #expect(tracks.count == 20)
    for msg in tracks {
      let i = try #require(msg.properties["i"] as? Int)
      #expect(msg.userId == "u\(i)")
    }
    try await client.track(Event(name: "after"))
    #expect(capture.tracks.current.last?.userId == "")
  }

  // MARK: - Other operations

  @Test func identifyGroupPageAliasReachProviders() async throws {
    let capture = CaptureProvider()
    let client = Client(providers: [capture], context: AnalyticsContext(anonymousId: "anon"))

    try await client.identify(userId: "u1", traits: ["plan": "pro"])
    try await client.group(groupId: "g1", traits: ["size": 10])
    try await client.page(name: "Home", properties: ["path": "/"])
    try await client.alias(userId: "u1", previousId: "anon")

    let identify = try #require(capture.identifies.current.first)
    #expect(identify.userId == "u1")
    #expect(identify.anonymousId == "anon")
    #expect(identify.traits["plan"] as? String == "pro")

    let group = try #require(capture.groups.current.first)
    #expect(group.groupId == "g1")
    #expect(group.traits["size"] as? Int == 10)

    let page = try #require(capture.pages.current.first)
    #expect(page.name == "Home")
    #expect(page.properties["path"] as? String == "/")

    let alias = try #require(capture.aliases.current.first)
    #expect(alias.userId == "u1")
    #expect(alias.previousId == "anon")
  }

  @Test func identifyHooksSeeTheOperation() async throws {
    let seen = Box<[HookContext]>([])
    let client = Client(
      providers: [CaptureProvider()], hooks: [RecordingHook("h", log: Box([]), seen: seen)])

    try await client.identify(userId: "u1")

    #expect(seen.current.first?.operation == .identify)
    #expect(seen.current.first?.eventName == "$identify")
  }

  @Test func identifyAndAliasHooksSeeTheExplicitUserWhenNothingAmbientIsSet() async throws {
    let seen = Box<[HookContext]>([])
    let capture = CaptureProvider()
    let client = Client(
      providers: [capture], hooks: [RecordingHook("h", log: Box([]), seen: seen)])

    try await client.identify(userId: "u1")
    try await client.alias(userId: "u2", previousId: "anon")

    #expect(seen.current.map(\.context.userId) == ["u1", "u2"])
    #expect(capture.identifies.current.first?.userId == "u1")
    #expect(capture.aliases.current.first?.userId == "u2")
  }

  @Test func identityHashSamplingEvaluatesTheIdentifiedUser() async throws {
    let capture = CaptureProvider()
    let sampling = SamplingHook { _ in SamplingPolicy(strategy: .userIdHash, rate: 0.5) }
    let client = Client(providers: [capture], hooks: [sampling])

    // "user-42" is kept at 0.5; the empty id, which hooks used to see, is dropped.
    try await client.identify(userId: "user-42")
    #expect(capture.identifies.current.map(\.userId) == ["user-42"])
  }

  @Test func ambientUserStillWinsForIdentify() async throws {
    let seen = Box<[HookContext]>([])
    let client = Client(
      providers: [CaptureProvider()], hooks: [RecordingHook("h", log: Box([]), seen: seen)],
      context: AnalyticsContext(userId: "ambient"))

    try await client.identify(userId: "explicit")

    #expect(seen.current.first?.context.userId == "ambient")
  }

  @Test func ipAliasesResolveByLevelNotBySpelling() async throws {
    for (globalKey, invocationKey) in [("ip_address", "ip"), ("ip", "ip_address"), ("ip", "ip")] {
      resetGlobalState()
      setGlobalContext(AnalyticsContext(attributes: [globalKey: "10.0.0.1"]))
      let capture = CaptureProvider()
      let client = Client(providers: [capture])

      try await client.track(
        Event(name: "E"),
        options: TrackOptions(
          contextOverride: AnalyticsContext(attributes: [invocationKey: "10.0.0.2"])))

      let ctx = try #require(capture.tracks.current.first).context
      #expect(ctx.ipAddress == "10.0.0.2", "global \(globalKey), invocation \(invocationKey)")
      #expect(ctx.extra?["ip"] == nil)
    }
  }

  @Test func flushAndShutdownReachEveryProvider() async throws {
    let a = CaptureProvider(name: "a")
    let b = CaptureProvider(name: "b")
    let client = Client(providers: [a, b])

    try await client.flush()
    try await client.shutdown()

    #expect(a.flushes.current == 1 && b.flushes.current == 1)
    #expect(a.shutdowns.current == 1 && b.shutdowns.current == 1)
  }

  // MARK: - Built-in hooks through the client

  @Test func validationHookSeesRealPropertiesThroughTheClient() async throws {
    let capture = CaptureProvider()
    let schema = EventSchema(
      eventName: "Product Viewed",
      properties: ["product_id": PropertySchema(type: .string, required: true)])
    let validation = ValidationHook { $0 == schema.eventName ? schema : nil }
    let client = Client(providers: [capture], hooks: [validation])

    try await client.track(Event(name: "Product Viewed", properties: ["product_id": "p1"]))
    #expect(capture.tracks.current.count == 1)

    await #expect(throws: ValidationError.self) {
      try await client.track(Event(name: "Product Viewed", properties: ["product_id": 42]))
    }
    #expect(capture.tracks.current.count == 1)
  }

  @Test func sampledOutEventIsNotDelivered() async throws {
    let capture = CaptureProvider()
    let sampling = SamplingHook { _ in SamplingPolicy(strategy: .userIdHash, rate: 0.5) }
    let client = Client(providers: [capture], hooks: [sampling])

    // "user-1" hashes to 0.958 and "user-42" to 0.009 (see SamplingTests).
    let dropped = try await client.trackDetailed(
      Event(name: "E"), options: TrackOptions(contextOverride: AnalyticsContext(userId: "user-1")))
    #expect(dropped.dropped)
    #expect(dropped.dropReason == "sampling policy")
    #expect(dropped.success.isEmpty && dropped.failed.isEmpty)
    try await client.track(
      Event(name: "E"), options: TrackOptions(contextOverride: AnalyticsContext(userId: "user-42")))

    #expect(capture.tracks.current.map(\.userId) == ["user-42"])
  }
}
