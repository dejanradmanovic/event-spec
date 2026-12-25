import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecRudderStack

/// Answers with the queued statuses in order, then with success.
private final class Statuses: @unchecked Sendable {
  private let lock = NSLock()
  private var pending: [Int]

  init(_ statuses: [Int]) { pending = statuses }

  func handle(_ request: TestServer.Request) -> TestServer.Reply {
    lock.lock()
    let status = pending.isEmpty ? 200 : pending.removeFirst()
    lock.unlock()
    var headers: [String: String] = [:]
    if (300..<400).contains(status) { headers["Location"] = "/elsewhere" }
    return .init(status: status, body: status == 200 ? #"{"success":true}"# : "", headers: headers)
  }
}

private let writeKey = "write-key-secret-1"
private let dataPlane = "https://dp.example"

/// The messages a request carries.
private func batch(_ request: TestServer.Request) -> [[String: Any]] {
  let object = (try? JSONSerialization.jsonObject(with: request.body)) as? [String: Any]
  return object?["batch"] as? [[String: Any]] ?? []
}

private func track(_ name: String) -> TrackMessage {
  TrackMessage(messageId: "m-\(name)", timestamp: wireTime, eventName: name, userId: "u1")
}

/// A track call whose message is exactly `size` bytes as JSON.
private func sized(_ i: Int, _ size: Int) -> TrackMessage {
  let base =
    #"{"type":"track","messageId":"m-00","channel":"server","originalTimestamp":"2026-01-01T12:00:00.123Z","sentAt":"2026-01-01T12:00:05.000Z","userId":"u1","event":"A","properties":{"s":""},"context":{}}"#
    .utf8.count
  return TrackMessage(
    messageId: String(format: "m-%02d", i), timestamp: wireTime, eventName: "A",
    properties: ["s": String(repeating: "x", count: size - base)], userId: "u1")
}

// 17 messages of 30,116 bytes, with the commas between them and the body around them, make
// exactly maxRequestBytes.
private let fill = 30_116
private let perRequest = 17

private func config(_ url: String, retries: Int = 3, batchSize: Int = 100) -> RudderStackConfig {
  RudderStackConfig(
    apiKey: writeKey, dataPlaneURL: url,
    providerConfig: ProviderConfig(
      batchSize: batchSize, flushInterval: 0,
      retry: RetryConfig(maxRetries: retries, initialBackoff: 0.001, maxBackoff: 0.001)))
}

/// Runs `body` against a server answering with `statuses`, and returns what it received.
private func serve(
  _ statuses: [Int] = [],
  _ body: (TestServer) async throws -> Void
) async throws -> [TestServer.Request] {
  let scripted = Statuses(statuses)
  let server = try TestServer { scripted.handle($0) }
  defer { server.stop() }
  try await body(server)
  return server.requests
}

/// The error `flush` throws, as text.
private func flushError(_ p: RudderStackProvider) async -> String {
  do {
    try await p.flush()
    return ""
  } catch {
    return "\(error)"
  }
}

/// The error `call` throws, as text.
private func callError(_ call: () async throws -> Void) async -> String {
  do {
    try await call()
    return ""
  } catch {
    return "\(error)"
  }
}

@Suite(.serialized)
struct RudderStackProviderTests {
  // MARK: configuration

  @Test(arguments: [
    ("", dataPlane, "apiKey is required"),
    (writeKey, "", "dataPlaneURL is required"),
    (writeKey, " ", "dataPlaneURL is required"),
    (writeKey, "dp.example", "dataPlaneURL: want an http or https URL"),
    (writeKey, "https://dp.example?x=1", "dataPlaneURL: want a URL without a query"),
    (writeKey, "https://u:p@dp.example", "credentials don't go in the URL"),
  ])
  func rejectsAnInvalidConfiguration(_ key: String, _ host: String, _ want: String) {
    do {
      _ = try RudderStackProvider(config: RudderStackConfig(apiKey: key, dataPlaneURL: host))
      Issue.record("no error for \(host)")
    } catch {
      #expect("\(error)".contains(want))
      #expect(!"\(error)".contains("u:p"))
    }
  }

  @Test func reportsItsCapabilities() throws {
    let p = try RudderStackProvider(config: config(dataPlane))
    #expect(p.metadata.name == "rudderstack")
    let c = p.metadata.capabilities
    #expect(c.track && c.identify && c.group && c.page && c.alias)
  }

  @Test func redactsTheSecrets() throws {
    var c = RudderStackConfig(apiKey: writeKey, dataPlaneURL: "https://u:host-pass@dp.example")
    c.providerConfig.proxyURL = "https://user:proxy-pass@proxy.example"
    c.providerConfig.proxyMode = .reverseProxy
    var ok = c
    ok.dataPlaneURL = dataPlane
    let p = try RudderStackProvider(config: ok)
    for s in [c.description, c.debugDescription, "\(c)", p.description, "\(p)"] {
      for secret in [writeKey, "proxy-pass", "host-pass"] { #expect(!s.contains(secret), "\(s)") }
    }
    #expect(p.description.hasPrefix("RudderStackProvider("))
  }

  // MARK: sending

  @Test func authenticatesWithTheWriteKeyAsTheBasicUsername() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url))
      try await p.track(track("A"))
      try await p.flush()
    }
    let r = try #require(requests.first)
    #expect(requests.count == 1)
    #expect(r.path == "/v1/batch")
    #expect(
      r.headers["authorization"] == "Basic " + Data("\(writeKey):".utf8).base64EncodedString())
    #expect(r.headers["content-type"] == "application/json")
  }

  @Test func rejectsACallRudderStackWouldReject() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url))
      let noID = "neither a user ID nor an anonymous ID"
      let cases: [(() async throws -> Void, String)] = [
        (
          { try await p.track(TrackMessage(messageId: "m", timestamp: wireTime, eventName: "A")) },
          noID
        ),
        (
          {
            try await p.identify(IdentifyMessage(messageId: "m", timestamp: wireTime, userId: ""))
          }, noID
        ),
        (
          { try await p.page(PageMessage(messageId: "m", timestamp: wireTime, name: "Home")) }, noID
        ),
        (
          {
            try await p.group(
              GroupMessage(messageId: "m", timestamp: wireTime, userId: "u1", groupId: ""))
          }, "group needs a group ID"
        ),
        (
          { try await p.group(GroupMessage(messageId: "m", timestamp: wireTime, groupId: "g1")) },
          noID
        ),
        (
          {
            try await p.alias(
              AliasMessage(messageId: "m", timestamp: wireTime, userId: "u1", previousId: ""))
          }, "alias needs a user ID and a previous ID"
        ),
        (
          {
            try await p.track(
              TrackMessage(
                messageId: "m", timestamp: wireTime, eventName: "A", properties: ["n": Double.nan],
                userId: "u1"))
          }, "properties.n holds"
        ),
      ]
      for (call, want) in cases {
        let error = await callError(call)
        #expect(error.contains(want), "\(error)")
      }
      try await p.flush()
    }
    #expect(requests.isEmpty)
  }

  @Test func rejectsAMessageOverTheLimit() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url))
      let error = await callError {
        try await p.track(sized(0, RudderStackConfig.maxMessageBytes + 1))
      }
      #expect(
        error.contains(
          "rudderstack: the track call is 32769 bytes as JSON; the most a message may be is 32768"))
      try await p.track(sized(0, RudderStackConfig.maxMessageBytes))
      try await p.flush()
    }
    #expect(requests.count == 1)
  }

  @Test func measuresAMessageInUTF8Bytes() async throws {
    let p = try RudderStackProvider(config: config(dataPlane))
    // "é" is 2 bytes in UTF-8: maxMessageBytes / 2 of them are over the limit.
    let big = String(repeating: "\u{e9}", count: RudderStackConfig.maxMessageBytes / 2)
    let error = await callError {
      try await p.track(
        TrackMessage(
          messageId: "m", timestamp: wireTime, eventName: "A", properties: ["s": big],
          userId: "u1"))
    }
    #expect(error.contains("the most a message may be is 32768"))
  }

  @Test func fillsARequestToTheLimitExactly() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url, batchSize: 1000))
      for i in 0..<(2 * perRequest) { try await p.track(sized(i, fill)) }
      try await p.flush()
    }
    #expect(
      requests.map(\.body.count) == [
        RudderStackConfig.maxRequestBytes, RudderStackConfig.maxRequestBytes,
      ])
  }

  @Test func splitsARequestOneByteOverTheLimit() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url, batchSize: 1000))
      for i in 0..<perRequest { try await p.track(sized(i, i == perRequest - 1 ? fill + 1 : fill)) }
      try await p.flush()
    }
    #expect(requests.map { batch($0).count } == [perRequest - 1, 1])
  }

  @Test func splitsBatchesBySizeAndKeepsTheCallOrder() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url, batchSize: 1000))
      for i in 0..<40 { try await p.track(sized(i, 30_000)) }
      try await p.flush()
    }
    #expect(requests.count == 3)
    let ids = requests.flatMap { batch($0).map { $0["messageId"] as? String ?? "" } }
    #expect(ids == (0..<40).map { String(format: "m-%02d", $0) })
    for r in requests { #expect(r.body.count <= RudderStackConfig.maxRequestBytes) }
  }

  @Test func sendsInBatchesOfBatchSize() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url, batchSize: 2))
      for name in ["A", "B", "C", "D", "E"] { try await p.track(track(name)) }
      try await p.flush()
    }
    #expect(requests.map { batch($0).count } == [2, 2, 1])
  }

  @Test func sendsEmptyTraitsAndLeavesOutEmptyContext() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url))
      let context = MessageContext(locale: "", app: [:], os: ["name": "iOS"])
      try await p.identify(
        IdentifyMessage(messageId: "m", timestamp: wireTime, userId: "u1", context: context))
      try await p.flush()
    }
    let message = try #require(requests.first.map(batch)?.first)
    #expect((message["traits"] as? [String: Any])?.isEmpty == true)
    let context = try #require(message["context"] as? [String: Any])
    #expect(context.keys.sorted() == ["os"])
  }

  @Test func givesACallWithoutAMessageIDARandomOne() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url))
      try await p.track(
        TrackMessage(messageId: "", timestamp: wireTime, eventName: "A", userId: "u1"))
      try await p.track(
        TrackMessage(messageId: "", timestamp: wireTime, eventName: "B", userId: "u1"))
      try await p.flush()
    }
    let ids = requests.flatMap { batch($0).map { $0["messageId"] as? String ?? "" } }
    let uuid = #/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/#
    #expect(ids.count == 2)
    for id in ids { #expect(id.wholeMatch(of: uuid) != nil, "\(id)") }
    #expect(ids[0] != ids[1])
  }

  @Test(arguments: [
    (RudderStackConfig.defaultChannel, "server"), (" ", "server"), ("web", "web"),
  ])
  func sendsTheChannelSetOrServer(_ channel: String, _ want: String) async throws {
    let requests = try await serve { server in
      var c = config(server.url)
      c.channel = channel
      let p = try RudderStackProvider(config: c)
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.first.map(batch)?.first?["channel"] as? String == want)
  }

  @Test func sendsTheCallTimeAndTheSendTimeAndNoTimestamp() async throws {
    let sent = Date(timeIntervalSince1970: 1_767_268_805)  // 2026-01-01T12:00:05Z
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url), transport: nil, now: { sent })
      try await p.track(track("A"))
      try await p.track(track("B"))
      try await p.flush()
    }
    let r = try #require(requests.first)
    let object = try #require(try JSONSerialization.jsonObject(with: r.body) as? [String: Any])
    #expect(object.keys.sorted() == ["batch"])
    let messages = batch(r)
    #expect(messages.count == 2)
    for m in messages {
      #expect(m["originalTimestamp"] as? String == "2026-01-01T12:00:00.123Z")
      #expect(m["sentAt"] as? String == "2026-01-01T12:00:05.000Z")
      #expect(m["timestamp"] == nil)
    }
  }

  @Test func keepsTheDataPlanePath() async throws {
    let requests = try await serve { server in
      let p = try RudderStackProvider(config: config(server.url + "/rs//"))
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.map(\.path) == ["/rs/v1/batch"])
  }

  @Test func sendsThroughAReverseProxy() async throws {
    let requests = try await serve { server in
      var c = config(dataPlane)
      c.providerConfig.proxyURL = server.url + "/rs"
      c.providerConfig.proxyMode = .reverseProxy
      let p = try RudderStackProvider(config: c)
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.map(\.path) == ["/rs/v1/batch"])
  }

  @Test func sendsEveryRequestToACustomProxy() async throws {
    let requests = try await serve { server in
      var c = config(dataPlane, batchSize: 1)
      c.providerConfig.proxyURL = server.url + "/collect"
      c.providerConfig.proxyMode = .custom
      let p = try RudderStackProvider(config: c)
      try await p.track(track("A"))
      try await p.identify(IdentifyMessage(messageId: "m", timestamp: wireTime, userId: "u1"))
      try await p.flush()
    }
    #expect(requests.map(\.path) == ["/collect", "/collect"])
  }

  @Test func retriesRateLimitingAndServerErrorsWithTheSameBody() async throws {
    let requests = try await serve([429, 500, 502, 503]) { server in
      let p = try RudderStackProvider(config: config(server.url, retries: 4))
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.count == 5)
    for r in requests { #expect(r.body == requests[0].body) }
  }

  @Test func givesUpAfterTheRetries() async throws {
    var message = ""
    let requests = try await serve([503, 503, 503, 503]) { server in
      let p = try RudderStackProvider(config: config(server.url))
      try await p.track(track("A"))
      message = await flushError(p)
    }
    #expect(message.contains("HTTP 503"), "\(message)")
    #expect(requests.count == 4)
  }

  @Test(arguments: [
    (400, "HTTP 400: RudderStack rejected the batch as malformed"),
    (401, "HTTP 401: RudderStack rejected the write key"),
    (404, "HTTP 404: the source is disabled, or the URL is not a RudderStack data plane"),
    (403, "HTTP 403"),
    (408, "HTTP 408"),
    (413, "HTTP 413: the request is too large; lower batchSize"),
    (422, "HTTP 422"),
    (501, "HTTP 501"),
    (302, "HTTP 302: redirects are not followed"),
  ])
  func failsWithoutARetry(_ status: Int, _ want: String) async throws {
    var message = ""
    var url = ""
    let requests = try await serve([status]) { server in
      url = server.url
      let p = try RudderStackProvider(config: config(server.url))
      try await p.track(track("A"))
      message = await flushError(p)
    }
    #expect(message.contains("rudderstack: batch to \(url): \(want)"), "\(message)")
    #expect(!message.contains(writeKey))
    #expect(requests.count == 1)
  }

  @Test func sendsEveryBatchAndJoinsTheErrors() async throws {
    var message = ""
    let requests = try await serve([401, 200, 400]) { server in
      let p = try RudderStackProvider(config: config(server.url))
      for i in 0..<40 { try await p.track(sized(i, 30_000)) }
      message = await flushError(p)
    }
    #expect(message.contains("rudderstack: 2 requests failed"), "\(message)")
    #expect(message.contains("HTTP 401"))
    #expect(message.contains("HTTP 400"))
    #expect(requests.count == 3)
  }

  @Test func flushesOnShutdown() async throws {
    let requests = try await serve { server in
      var c = config(server.url)
      c.providerConfig.flushInterval = 60
      let p = try RudderStackProvider(config: c)
      try await p.track(track("A"))
      try await p.shutdown()
      let error = await callError { try await p.track(track("B")) }
      #expect(!error.isEmpty)
    }
    #expect(requests.count == 1)
  }
}
