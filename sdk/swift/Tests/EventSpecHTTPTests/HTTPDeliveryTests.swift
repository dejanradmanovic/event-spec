import EventSpecAnalytics
import EventSpecHTTP
import Foundation
import Testing

final class ScriptedTransport: HTTPTransport, @unchecked Sendable {
  private let lock = NSLock()
  private var statuses: [Int]
  private var recorded: [HTTPRequest] = []

  init(_ statuses: [Int]) { self.statuses = statuses }

  var requests: [HTTPRequest] {
    lock.lock()
    defer { lock.unlock() }
    return recorded
  }

  private func next(_ request: HTTPRequest) -> Int {
    lock.lock()
    defer { lock.unlock() }
    recorded.append(request)
    return statuses.count > 1 ? statuses.removeFirst() : statuses[0]
  }

  func send(_ request: HTTPRequest) async throws -> HTTPResponse {
    HTTPResponse(statusCode: next(request))
  }
}

struct HTTPSenderTests {
  let url = URL(string: "https://example.test/x")!

  func sender(_ transport: ScriptedTransport, headers: [String: String] = [:]) -> HTTPSender {
    HTTPSender(
      headers: headers, transport: transport,
      retry: RetryConfig(initialBackoff: 0.001, maxBackoff: 0.01),
      rateLimit: RateLimitConfig(requestsPerSecond: 0),
      isSuccess: { (200..<300).contains($0) })
  }

  @Test func addsJSONHeadersAndCallerHeaders() async throws {
    let transport = ScriptedTransport([204])
    try await sender(transport, headers: ["Authorization": "Bearer t"]).post(
      Data("{}".utf8), to: url)

    let request = try #require(transport.requests.first)
    #expect(request.method == "POST")
    #expect(request.url == url)
    #expect(request.headers["Content-Type"] == "application/json")
    #expect(request.headers["Accept"] == "application/json")
    #expect(request.headers["Authorization"] == "Bearer t")
  }

  @Test func successIsDecidedByTheCaller() async throws {
    let transport = ScriptedTransport([302])
    await #expect(throws: HTTPDeliveryError.unexpectedStatus(302)) {
      try await sender(transport).post(Data(), to: url)
    }
    #expect(transport.requests.count == 1)
  }

  @Test func retryableStatusesAreRetried() async throws {
    let transport = ScriptedTransport([503, 429, 201])
    try await sender(transport).post(Data(), to: url)
    #expect(transport.requests.count == 3)
  }
}

struct ProxyURLTests {
  @Test func proxyModesRewriteTheURL() throws {
    let endpoint = "https://api2.amplitude.com/batch"
    let cases: [(ProxyMode, String?, String)] = [
      (.direct, "https://proxy.example.com/amp", endpoint),
      (.reverseProxy, nil, endpoint),
      (.reverseProxy, "https://proxy.example.com", "https://proxy.example.com/batch"),
      (.reverseProxy, "https://proxy.example.com/", "https://proxy.example.com/batch"),
      (
        .reverseProxy, "https://proxy.example.com:8443/amp/",
        "https://proxy.example.com:8443/amp/batch"
      ),
      (.custom, "https://collect.example.com/a/b", "https://collect.example.com/a/b"),
    ]
    for (mode, proxy, want) in cases {
      let config = ProviderConfig(proxyURL: proxy, proxyMode: mode)
      #expect(
        try resolveURL(endpoint: endpoint, config: config).absoluteString == want,
        "\(mode) \(proxy ?? "nil")")
    }
  }

  @Test func invalidURLsThrow() {
    #expect(throws: HTTPDeliveryError.invalidURL("not a url")) {
      _ = try resolveURL(endpoint: "not a url", config: ProviderConfig())
    }
    #expect(throws: HTTPDeliveryError.invalidURL("::bad")) {
      _ = try resolveURL(
        endpoint: "https://ok.test/x", config: ProviderConfig(proxyURL: "::bad", proxyMode: .custom)
      )
    }
  }
}

struct RateLimiterTests {
  @Test func extremeRatesDoNotTrap() async throws {
    let huge = try #require(RateLimiter(RateLimitConfig(requestsPerSecond: 1e300)))
    try await huge.acquire()
    #expect(RateLimiter(RateLimitConfig(requestsPerSecond: 1e-300)) != nil)
    #expect(RateLimiter(RateLimitConfig(requestsPerSecond: 0)) == nil)
    #expect(nanoseconds(1e300) == UInt64.max)
    #expect(nanoseconds(.infinity) == UInt64.max)
    #expect(nanoseconds(.nan) == 0)
    #expect(nanoseconds(-1) == 0)
  }
}

struct JSONValuesTests {
  @Test func keepsTypesAndTruncatesOnlyWhenAsked() throws {
    let long = String(repeating: "é", count: 1500)
    let input: [String: Any?] = [
      "i": 3, "d": 9.5, "b": true, "n": nil, "s": long,
      "nested": ["list": ["a", 1, false] as [Any]] as [String: Any],
    ]

    let kept = try JSONValues.coerce(input, path: "p")
    #expect(kept["i"] as? Int == 3)
    #expect(kept["d"] as? Double == 9.5)
    #expect(kept["b"] as? Bool == true)
    #expect(kept["n"] is NSNull)
    #expect((kept["s"] as? String)?.unicodeScalars.count == 1500)
    let list = try #require((kept["nested"] as? [String: Any])?["list"] as? [Any])
    #expect(list.count == 3)

    let cut = try JSONValues.coerce(input, path: "p", maxStringLength: 1024)
    #expect((cut["s"] as? String)?.unicodeScalars.count == 1024)
  }

  @Test func rejectsWhatJSONCannotHold() {
    struct Opaque {}
    #expect(throws: HTTPDeliveryError.unencodableValue(path: "p.v", type: "nan")) {
      _ = try JSONValues.coerce(["v": Double.nan], path: "p")
    }
    #expect(throws: HTTPDeliveryError.self) {
      _ = try JSONValues.coerce(["v": Opaque()], path: "p")
    }
  }
}
