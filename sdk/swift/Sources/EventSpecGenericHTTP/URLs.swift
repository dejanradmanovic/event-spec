import Foundation

/// An absolute URL split into its raw parts, kept as written so nothing is re-encoded.
struct RawURL: Equatable {
  var scheme: String
  /// `user:password@host:port`, as written.
  var authority: String
  var path: String
  var query: String?

  /// Parses an absolute `http` or `https` URL with a host, or returns nil.
  init?(_ raw: String) {
    guard let components = URLComponents(string: raw),
      let scheme = components.scheme?.lowercased(), scheme == "http" || scheme == "https",
      let host = components.host, !host.isEmpty,
      let separator = raw.range(of: "://")
    else { return nil }
    var rest = raw[separator.upperBound...]
    if let hash = rest.firstIndex(of: "#") { rest = rest[..<hash] }
    let authorityEnd = rest.firstIndex { $0 == "/" || $0 == "?" } ?? rest.endIndex
    self.scheme = scheme
    self.authority = String(rest[..<authorityEnd])
    rest = rest[authorityEnd...]
    if let mark = rest.firstIndex(of: "?") {
      self.path = String(rest[..<mark])
      self.query = String(rest[rest.index(after: mark)...])
    } else {
      self.path = String(rest)
      self.query = nil
    }
  }

  /// `user:password` when the authority has them, still percent-encoded.
  var userInfo: String? {
    guard let at = authority.lastIndex(of: "@") else { return nil }
    return String(authority[..<at])
  }

  var hostAndPort: String {
    guard let at = authority.lastIndex(of: "@") else { return authority }
    return String(authority[authority.index(after: at)...])
  }

  var string: String {
    "\(scheme)://\(authority)\(path)" + (query.map { $0.isEmpty ? "" : "?\($0)" } ?? "")
  }
}

/// Parses an absolute `http` or `https` URL, or throws naming `field`.
func parseAbsolute(_ field: String, _ raw: String?) throws -> RawURL {
  guard let raw, !raw.trimmingCharacters(in: .whitespaces).isEmpty else {
    throw GenericHTTPError.invalidConfiguration("\(field) is required")
  }
  guard let url = RawURL(raw) else {
    throw GenericHTTPError.invalidConfiguration(
      "\(field): want an absolute http or https URL, got \(redactURL(raw))")
  }
  return url
}

/// Returns an absolute endpoint as is, and joins a path to `base`, keeping base's path. A query in
/// either is kept; the endpoint's values win, and a merged query is written with its keys sorted,
/// as the Go provider writes it.
func resolveEndpoint(_ field: String, base: RawURL, endpoint: String) throws -> RawURL {
  let lower = endpoint.lowercased()
  if lower.hasPrefix("http://") || lower.hasPrefix("https://") {
    return try parseAbsolute(field, endpoint)
  }
  if endpoint.hasPrefix("//")
    || endpoint.range(of: "^[A-Za-z][A-Za-z0-9+.-]*:", options: .regularExpression) != nil
  {
    throw GenericHTTPError.invalidConfiguration(
      "\(field): want a path such as /v1/track or an absolute http or https URL, got "
        + redactURL(endpoint, relative: true))
  }
  let noFragment = endpoint.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false)[0]
  let parts = noFragment.split(separator: "?", maxSplits: 1, omittingEmptySubsequences: false)
  let path = String(parts[0])
  let query = parts.count > 1 ? String(parts[1]) : ""

  var out = base
  var basePath = base.path
  while basePath.hasSuffix("/") { basePath.removeLast() }
  out.path = basePath + "/" + path.drop { $0 == "/" }
  if !query.isEmpty {
    var merged = parseQuery(base.query)
    for (key, values) in parseQuery(query) { merged[key] = values }
    out.query = merged.keys.sorted().flatMap { key in
      merged[key]!.map { "\(formEscape(key))=\(formEscape($0))" }
    }.joined(separator: "&")
  }
  return out
}

/// Decodes a query as Go's `url.ParseQuery` does: `+` is a space.
func parseQuery(_ raw: String?) -> [String: [String]] {
  guard let raw, !raw.isEmpty else { return [:] }
  var out: [String: [String]] = [:]
  for pair in raw.split(separator: "&") where !pair.isEmpty {
    let kv = pair.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false)
    let key = formUnescape(String(kv[0]))
    out[key, default: []].append(kv.count > 1 ? formUnescape(String(kv[1])) : "")
  }
  return out
}

private func formUnescape(_ s: String) -> String {
  let spaced = s.replacingOccurrences(of: "+", with: " ")
  return spaced.removingPercentEncoding ?? spaced
}

/// Keeps a URL's scheme, host and path, and hides its credentials and query values, which can
/// hold secrets. With `relative`, a path such as `/v1/track?sig=x` is accepted too.
func redactURL(_ raw: String, relative: Bool = false) -> String {
  var path: String
  var query: String?
  var prefix = ""
  if let url = RawURL(raw) {
    prefix = "\(url.scheme)://" + (url.userInfo != nil ? "redacted@" : "") + url.hostAndPort
    path = url.path
    query = url.query
  } else if relative, !raw.contains("://") {
    let noFragment = raw.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false)[0]
    let parts = noFragment.split(separator: "?", maxSplits: 1, omittingEmptySubsequences: false)
    path = String(parts[0])
    query = parts.count > 1 ? String(parts[1]) : nil
  } else {
    return "[unparseable URL]"
  }
  let keys = parseQuery(query).keys.sorted().map { "\(formEscape($0))=redacted" }
  return prefix + path + (keys.isEmpty ? "" : "?" + keys.joined(separator: "&"))
}

/// Encodes `s` for `application/x-www-form-urlencoded` as Go's `url.QueryEscape` does: every
/// byte but letters, digits and `-_.~` is escaped, and a space is `+`.
func formEscape(_ s: String) -> String {
  var out = ""
  for byte in s.utf8 {
    switch byte {
    case UInt8(ascii: "a")...UInt8(ascii: "z"), UInt8(ascii: "A")...UInt8(ascii: "Z"),
      UInt8(ascii: "0")...UInt8(ascii: "9"), UInt8(ascii: "-"), UInt8(ascii: "_"),
      UInt8(ascii: "."), UInt8(ascii: "~"):
      out.append(Character(Unicode.Scalar(byte)))
    case UInt8(ascii: " "):
      out.append("+")
    default:
      out += String(format: "%%%02X", byte)
    }
  }
  return out
}

/// Encodes `values` with the keys sorted, as Go's `url.Values.Encode` does.
func formEncode(_ values: [String: String]) -> String {
  values.keys.sorted().map { "\(formEscape($0))=\(formEscape(values[$0]!))" }
    .joined(separator: "&")
}

/// Takes `user:password` out of a URL and returns it as an HTTP Basic `Authorization` value, as
/// Go's client does.
func moveCredentials(_ url: RawURL) -> (RawURL, basicAuth: String?) {
  guard let userInfo = url.userInfo else { return (url, nil) }
  var stripped = url
  stripped.authority = url.hostAndPort
  let decoded = userInfo.removingPercentEncoding ?? userInfo
  return (stripped, "Basic " + Data(decoded.utf8).base64EncodedString())
}
