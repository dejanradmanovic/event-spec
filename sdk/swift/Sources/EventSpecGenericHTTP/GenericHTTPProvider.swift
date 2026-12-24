import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, as for the other providers.
@_exported import EventSpecHTTP
import Foundation

/// Sends analytics calls as JSON to configurable HTTP endpoints.
///
/// Capabilities: track, identify, group, page and alias. Every call is queued and sent in batches
/// (`providerConfig.batchSize`, `flushInterval`), one request per operation, or one request per
/// event with `singleEvent`.
///
/// The default transport doesn't follow redirects: a 3xx fails the request, so its headers,
/// credentials included, never go to the address the response names. A transport you pass in
/// decides that for itself.
public final class GenericHTTPProvider: Provider, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public let metadata = ProviderMetadata(
    name: "generic-http",
    version: "0.1.0",
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: true, alias: true)
  )

  public let description: String
  public var debugDescription: String { description }

  private let queue: EventQueue<QueuedEvent>

  /// Throws `GenericHTTPError.invalidConfiguration` when the configuration is invalid.
  public init(config: GenericHTTPConfig, transport: (any HTTPTransport)? = nil) throws {
    let pc = config.providerConfig
    let base = try parseAbsolute("baseURL", config.baseURL)
    var endpoints: [GenericHTTPOperation: Endpoint] = [:]
    for operation in GenericHTTPOperation.allCases {
      let field = "endpoints.\(operation.rawValue)"
      let value = config.endpoints[operation].flatMap { $0.isEmpty ? nil : $0 }
      let resolved = try resolveEndpoint(
        field, base: base, endpoint: value ?? operation.defaultEndpoint)
      endpoints[operation] = try Endpoint(
        field: field, url: resolved, config: pc, operation: operation)
    }

    let method = config.method.uppercased()
    guard method == "POST" || method == "PUT" else {
      throw GenericHTTPError.invalidConfiguration(
        "method: want POST or PUT, got \"\(config.method)\"")
    }

    let sources = [config.apiKey != nil, config.auth != nil, config.tokenSource != nil]
      .filter { $0 }.count
    guard sources <= 1 else {
      throw GenericHTTPError.invalidConfiguration("set only one of apiKey, auth and tokenSource")
    }
    for (name, value) in config.headers {
      guard !name.isEmpty, name.unicodeScalars.allSatisfy(isTokenCharacter) else {
        throw GenericHTTPError.invalidConfiguration(
          "headers: \"\(name)\" is not a valid header name")
      }
      // Scalars, not Characters: "\r\n" is a single Character and would equal neither.
      guard !value.unicodeScalars.contains(where: { $0 == "\r" || $0 == "\n" || $0 == "\0" })
      else {
        throw GenericHTTPError.invalidConfiguration(
          "headers.\(name): the value contains a line break")
      }
      if name.lowercased() == "content-type" {
        throw GenericHTTPError.invalidConfiguration(
          "headers: Content-Type is always application/json and can't be set")
      }
      if name.lowercased() == "authorization", sources > 0 {
        throw GenericHTTPError.invalidConfiguration(
          "headers: Authorization can't be set together with apiKey, auth or tokenSource")
      }
    }

    let transport = transport ?? URLSessionTransport(timeout: pc.timeout, followRedirects: false)
    let tokens: TokenCache?
    if let source = config.tokenSource {
      tokens = TokenCache(fetch: source)
    } else if let auth = config.auth {
      let tokenURL = try parseAbsolute("auth.tokenURL", auth.tokenURL)
      guard !auth.clientId.isEmpty else {
        throw GenericHTTPError.invalidConfiguration("auth.clientId is required")
      }
      if auth.grantType == .refreshToken, auth.refreshToken?.isEmpty ?? true {
        throw GenericHTTPError.invalidConfiguration(
          "auth.refreshToken is required for the refresh_token grant")
      }
      let target = try Endpoint(field: "auth.tokenURL", url: tokenURL, config: pc, operation: nil)
      // Token requests aren't rate limited: the limit is for the endpoints.
      let tokenSender = HTTPSender(
        transport: transport, retry: pc.retry, rateLimit: RateLimitConfig(requestsPerSecond: 0),
        isSuccess: { (200..<300).contains($0) })
      let oauth = OAuth2Source(
        config: auth, tokenURL: target.url, urlBasicAuth: target.basicAuth, sender: tokenSender)
      tokens = TokenCache(fetch: { try await oauth.token() })
    } else {
      tokens = nil
    }

    var headers = config.headers
    headers["Content-Type"] = "application/json"
    let sender = Sender(
      endpoints: endpoints, method: method, headers: headers,
      apiKey: config.apiKey.flatMap { $0.isEmpty ? nil : $0 }, tokens: tokens,
      singleEvent: config.singleEvent,
      http: HTTPSender(
        transport: transport, retry: pc.retry, rateLimit: pc.rateLimit,
        isSuccess: { (200..<300).contains($0) }))
    self.queue = EventQueue(options: pc.queueOptions) { batch in try await sender.send(batch) }
    self.description = config.description.replacingOccurrences(
      of: "GenericHTTPConfig(", with: "GenericHTTPProvider(")
  }

  /// Each call is mapped when it is made, so an event that can't be encoded is reported for that
  /// call instead of failing the whole batch later.
  public func track(_ message: TrackMessage) async throws {
    try await queue.enqueue(QueuedEvent(.track, try GenericHTTPMapper.event(message)))
  }

  public func identify(_ message: IdentifyMessage) async throws {
    try await queue.enqueue(QueuedEvent(.identify, try GenericHTTPMapper.event(message)))
  }

  public func group(_ message: GroupMessage) async throws {
    try await queue.enqueue(QueuedEvent(.group, try GenericHTTPMapper.event(message)))
  }

  public func page(_ message: PageMessage) async throws {
    try await queue.enqueue(QueuedEvent(.page, try GenericHTTPMapper.event(message)))
  }

  public func alias(_ message: AliasMessage) async throws {
    try await queue.enqueue(QueuedEvent(.alias, try GenericHTTPMapper.event(message)))
  }

  /// Sends everything queued and waits for it.
  public func flush() async throws {
    try await queue.flush()
  }

  /// Flushes what is queued and rejects further calls.
  public func shutdown() async throws {
    try await queue.shutdown()
  }
}

/// RFC 9110 `tchar`.
private func isTokenCharacter(_ c: Unicode.Scalar) -> Bool {
  if c.isASCII, c.properties.isAlphabetic || ("0"..."9").contains(c) { return true }
  return "!#$%&'*+-.^_`|~".unicodeScalars.contains(c)
}

/// An event already mapped by `GenericHTTPMapper`: only strings, numbers, booleans, `NSNull`, and
/// fresh arrays and dictionaries of those, none of which is shared or mutated afterwards.
private struct QueuedEvent: @unchecked Sendable {
  let operation: GenericHTTPOperation
  let payload: [String: Any]

  init(_ operation: GenericHTTPOperation, _ payload: [String: Any]) {
    self.operation = operation
    self.payload = payload
  }
}

/// One endpoint's request URL, after the proxy settings, with URL credentials moved to a Basic
/// `Authorization` value.
private struct Endpoint: Sendable {
  let url: URL
  let basicAuth: String?
  let label: String

  init(field: String, url raw: RawURL, config: ProviderConfig, operation: GenericHTTPOperation?)
    throws
  {
    let proxied: URL
    do {
      proxied = try resolveURL(endpoint: raw.string, config: config)
    } catch {
      throw GenericHTTPError.invalidConfiguration(
        "\(field): invalid URL after the proxy settings: \(redactURL(raw.string))")
    }
    guard let parsed = RawURL(proxied.absoluteString) else {
      throw GenericHTTPError.invalidConfiguration("\(field): invalid URL \(redactURL(raw.string))")
    }
    let (stripped, basicAuth) = moveCredentials(parsed)
    guard let url = URL(string: stripped.string) else {
      throw GenericHTTPError.invalidConfiguration("\(field): invalid URL \(redactURL(raw.string))")
    }
    self.url = url
    self.basicAuth = basicAuth
    self.label = "\(operation?.rawValue ?? "token") to \(redactURL(raw.string))"
  }
}

/// Encodes batches and sends them. Shared by the provider and its queue, so the queue's flush
/// handler doesn't retain the provider.
private struct Sender: Sendable {
  let endpoints: [GenericHTTPOperation: Endpoint]
  let method: String
  let headers: [String: String]
  let apiKey: String?
  let tokens: TokenCache?
  let singleEvent: Bool
  let http: HTTPSender

  /// Sends a batch one operation at a time: in one request per operation, or one by one in
  /// single-event mode. Every request is attempted; a failure is thrown, and several are thrown
  /// as one `GenericHTTPError.multiple`.
  func send(_ batch: [QueuedEvent]) async throws {
    var errors: [GenericHTTPError] = []
    for operation in GenericHTTPOperation.allCases {
      let events = batch.filter { $0.operation == operation }.map(\.payload)
      if events.isEmpty { continue }
      let payloads: [Any] = singleEvent ? events : [["batch": events]]
      for payload in payloads {
        do {
          try await send(operation, payload)
        } catch let error as GenericHTTPError {
          errors.append(error)
        }
      }
    }
    switch errors.count {
    case 0: return
    case 1: throw errors[0]
    default: throw GenericHTTPError.multiple(errors)
    }
  }

  /// Makes one request to the operation's endpoint. With a token, a 401 refreshes it and resends
  /// once.
  private func send(_ operation: GenericHTTPOperation, _ payload: Any) async throws {
    let endpoint = endpoints[operation]!
    let body: Data
    do {
      body = try GenericHTTPMapper.encode(payload)
    } catch {
      throw GenericHTTPError.unencodableValue(path: operation.rawValue, type: "\(error)")
    }
    var attempt = 0
    while true {
      var token: String?
      if let tokens {
        do {
          token = try await tokens.get()
        } catch let error as GenericHTTPError {
          throw error
        } catch {
          // A token source's own error: its text is the app's, so it is kept.
          throw GenericHTTPError.tokenFailed("\(operation.rawValue): \(error)")
        }
      }
      var requestHeaders = headers
      if let token {
        requestHeaders["Authorization"] = "Bearer \(token)"
      } else if let apiKey {
        requestHeaders["Authorization"] = apiKey
      } else if let basic = endpoint.basicAuth,
        !requestHeaders.keys.contains(where: {
          $0.lowercased() == "authorization"
        })
      {
        requestHeaders["Authorization"] = basic
      }

      let response: HTTPResponse
      do {
        response = try await http.send(
          HTTPRequest(url: endpoint.url, method: method, headers: requestHeaders, body: body))
      } catch let error as HTTPDeliveryError {
        if case .unexpectedStatus(let status) = error {
          throw GenericHTTPError.unexpectedStatus(status, request: endpoint.label)
        }
        throw GenericHTTPError.requestFailed("\(endpoint.label): \(describe(error))")
      }

      if response.statusCode == 401, let tokens, let token {
        await tokens.invalidate(token)
        attempt += 1
        if attempt == 1 { continue }
      }
      guard (200..<300).contains(response.statusCode) else {
        throw GenericHTTPError.unexpectedStatus(response.statusCode, request: endpoint.label)
      }
      return
    }
  }
}
