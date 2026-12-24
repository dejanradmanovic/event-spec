import Foundation

#if canImport(FoundationNetworking)
  import FoundationNetworking
#endif

public struct HTTPRequest: Sendable {
  public var url: URL
  public var method: String
  public var headers: [String: String]
  public var body: Data

  public init(url: URL, method: String = "POST", headers: [String: String] = [:], body: Data) {
    self.url = url
    self.method = method
    self.headers = headers
    self.body = body
  }
}

public struct HTTPResponse: Sendable {
  public var statusCode: Int
  /// The response body. Only some providers read it, such as the generic HTTP provider's token
  /// requests; a transport may leave it empty for the others.
  public var body: Data

  public init(statusCode: Int, body: Data = Data()) {
    self.statusCode = statusCode
    self.body = body
  }
}

/// Sends one HTTP request. The providers add retries and rate limiting around it.
/// Inject your own to use a different HTTP stack, or a fake in tests.
public protocol HTTPTransport: Sendable {
  func send(_ request: HTTPRequest) async throws -> HTTPResponse
}

/// `HTTPTransport` on `URLSession`. Uses the completion-handler API so it works back to the
/// package's oldest supported platforms, and cancels the request when the calling task is
/// cancelled.
public struct URLSessionTransport: HTTPTransport {
  private let session: URLSession

  /// With `followRedirects` false, a 3xx response is returned as it is instead of being
  /// followed, so the request's headers, credentials included, never go to the address it names.
  public init(timeout: Double = 30, followRedirects: Bool = true) {
    let configuration = URLSessionConfiguration.ephemeral
    configuration.timeoutIntervalForRequest = timeout
    self.session = URLSession(
      configuration: configuration, delegate: followRedirects ? nil : RefuseRedirects(),
      delegateQueue: nil)
  }

  public init(session: URLSession) {
    self.session = session
  }

  public func send(_ request: HTTPRequest) async throws -> HTTPResponse {
    var urlRequest = URLRequest(url: request.url)
    urlRequest.httpMethod = request.method
    urlRequest.httpBody = request.body
    for (name, value) in request.headers {
      urlRequest.setValue(value, forHTTPHeaderField: name)
    }
    let pending = PendingTask()
    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { continuation in
        let task = session.dataTask(with: urlRequest) { data, response, error in
          if let error {
            continuation.resume(throwing: error)
          } else if let http = response as? HTTPURLResponse {
            continuation.resume(
              returning: HTTPResponse(statusCode: http.statusCode, body: data ?? Data()))
          } else {
            continuation.resume(throwing: URLError(.badServerResponse))
          }
        }
        pending.start(task)
      }
    } onCancel: {
      pending.cancel()
    }
  }
}

/// Answers every redirect with "don't follow", so the 3xx response is the task's result.
private final class RefuseRedirects: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
  func urlSession(
    _ session: URLSession, task: URLSessionTask,
    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
    completionHandler: @escaping @Sendable (URLRequest?) -> Void
  ) {
    completionHandler(nil)
  }
}

/// Holds the data task so a cancellation that arrives before or after it starts still cancels it.
private final class PendingTask: @unchecked Sendable {
  private let lock = NSLock()
  private var task: URLSessionDataTask?
  private var cancelled = false

  func start(_ task: URLSessionDataTask) {
    lock.lock()
    self.task = task
    let cancelled = self.cancelled
    lock.unlock()
    if cancelled { task.cancel() } else { task.resume() }
  }

  func cancel() {
    lock.lock()
    cancelled = true
    let task = self.task
    lock.unlock()
    task?.cancel()
  }
}
