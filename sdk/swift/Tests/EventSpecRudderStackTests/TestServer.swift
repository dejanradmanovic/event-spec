import Foundation

#if canImport(Glibc)
  import Glibc
#elseif canImport(Musl)
  import Musl
#elseif canImport(Darwin)
  import Darwin
#endif

/// A real HTTP/1.1 server on 127.0.0.1 for the tests, on plain sockets so the package needs no
/// server dependency. Each connection carries one request and is closed after the reply.
final class TestServer: @unchecked Sendable {
  struct Request: Sendable {
    let method: String
    /// The path and query, as sent.
    let target: String
    /// Header names in lowercase.
    let headers: [String: String]
    let body: Data

    var path: String { String(target.split(separator: "?", maxSplits: 1)[0]) }
    var bodyText: String { String(decoding: body, as: UTF8.self) }
  }

  struct Reply: Sendable {
    var status: Int
    var body: String = ""
    var headers: [String: String] = [:]
  }

  typealias Handler = @Sendable (Request) -> Reply

  let port: Int
  var url: String { "http://127.0.0.1:\(port)" }

  private let listener: Int32
  private let lock = NSLock()
  private var handler: Handler
  private var recorded: [Request] = []
  private var stopped = false

  init(_ handler: @escaping Handler = { _ in Reply(status: 200) }) throws {
    self.handler = handler
    #if canImport(Darwin)
      let fd = socket(AF_INET, SOCK_STREAM, 0)
    #else
      let fd = socket(AF_INET, Int32(SOCK_STREAM.rawValue), 0)
    #endif
    guard fd >= 0 else { throw POSIXError(.EIO) }
    var yes: Int32 = 1
    setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size))

    var address = sockaddr_in()
    address.sin_family = sa_family_t(AF_INET)
    address.sin_port = 0
    address.sin_addr.s_addr = inet_addr("127.0.0.1")
    let bound = withUnsafePointer(to: &address) {
      $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
        bind(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size))
      }
    }
    guard bound == 0, listen(fd, 64) == 0 else {
      close(fd)
      throw POSIXError(.EADDRINUSE)
    }
    var length = socklen_t(MemoryLayout<sockaddr_in>.size)
    _ = withUnsafeMutablePointer(to: &address) {
      $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { getsockname(fd, $0, &length) }
    }
    self.listener = fd
    self.port = Int(UInt16(bigEndian: address.sin_port))

    let thread = Thread { [self] in acceptLoop() }
    thread.start()
  }

  deinit { stop() }

  /// Replaces the handler for the requests that follow.
  func handle(_ handler: @escaping Handler) {
    lock.lock()
    self.handler = handler
    lock.unlock()
  }

  var requests: [Request] {
    lock.lock()
    defer { lock.unlock() }
    return recorded
  }

  func clear() {
    lock.lock()
    recorded = []
    lock.unlock()
  }

  /// Closes the listener, once: a second close could close whatever socket reused its number.
  func stop() {
    lock.lock()
    let first = !stopped
    stopped = true
    lock.unlock()
    guard first else { return }
    #if canImport(Darwin)
      shutdown(listener, SHUT_RDWR)
    #else
      shutdown(listener, Int32(SHUT_RDWR))
    #endif
    close(listener)
  }

  private func acceptLoop() {
    while true {
      let client = accept(listener, nil, nil)
      if client < 0 {
        // A signal interrupts accept; only a closed listener ends the loop.
        if errno == EINTR || errno == ECONNABORTED { continue }
        return
      }
      let thread = Thread { [self] in serve(client) }
      thread.start()
    }
  }

  /// `recv`, retried when a signal interrupts it.
  private func receive(_ client: Int32, _ chunk: inout [UInt8]) -> Int {
    while true {
      let n = recv(client, &chunk, chunk.count, 0)
      if n < 0, errno == EINTR { continue }
      return n
    }
  }

  private func serve(_ client: Int32) {
    defer { close(client) }
    var buffer = Data()
    var chunk = [UInt8](repeating: 0, count: 65_536)
    let separator = Data("\r\n\r\n".utf8)
    var headerEnd: Range<Data.Index>?
    while headerEnd == nil {
      let n = receive(client, &chunk)
      if n <= 0 { return }
      buffer.append(contentsOf: chunk[0..<n])
      headerEnd = buffer.range(of: separator)
    }
    let head = String(decoding: buffer[..<headerEnd!.lowerBound], as: UTF8.self)
    var lines = head.components(separatedBy: "\r\n")
    let requestLine = lines.removeFirst().split(separator: " ")
    var headers: [String: String] = [:]
    for line in lines {
      guard let colon = line.firstIndex(of: ":") else { continue }
      let name = line[..<colon].lowercased()
      let value = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
      headers[name] = headers[name].map { "\($0), \(value)" } ?? value
    }
    let length = Int(headers["content-length"] ?? "0") ?? 0
    var body = Data(buffer[headerEnd!.upperBound...])
    while body.count < length {
      let n = receive(client, &chunk)
      if n <= 0 { return }
      body.append(contentsOf: chunk[0..<n])
    }
    let request = Request(
      method: String(requestLine[0]), target: String(requestLine[1]), headers: headers,
      body: body)

    lock.lock()
    recorded.append(request)
    let handler = self.handler
    lock.unlock()
    let reply = handler(request)

    let payload = Data(reply.body.utf8)
    var response = "HTTP/1.1 \(reply.status) Status\r\nContent-Length: \(payload.count)\r\n"
    response += "Connection: close\r\n"
    for (name, value) in reply.headers { response += "\(name): \(value)\r\n" }
    response += "\r\n"
    let bytes = Data(response.utf8) + payload
    // A client that has hung up must not raise SIGPIPE, which would end the test process.
    #if canImport(Darwin)
      var on: Int32 = 1
      setsockopt(client, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))
      let flags: Int32 = 0
    #else
      let flags = Int32(MSG_NOSIGNAL)
    #endif
    _ = bytes.withUnsafeBytes { send(client, $0.baseAddress, $0.count, flags) }
  }
}
