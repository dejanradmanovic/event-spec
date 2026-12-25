import Foundation

/// The RFC 9562 URL namespace, 6ba7b811-9dad-11d1-80b4-00c04fd430c8, for UUIDs derived from
/// message IDs.
private let namespace: [UInt8] = [
  0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8,
]

/// The values Mixpanel rejects as an `$insert_id`.
private let invalidIDs: Set<String> = [
  "anon", "anonymous", "nil", "none", "null", "n/a", "na", "undefined", "unknown", "<nil>", "0",
  "-1", "true", "false", "[]", "{}", "00000000-0000-0000-0000-000000000000",
]

/// The `$insert_id` Mixpanel deduplicates an event by. A message ID Mixpanel accepts, at most 36
/// letters, digits and dashes, is used as is; any other is turned into a UUID version 5, so every
/// SDK and every retry sends the same one. A call without a message ID gets a random UUID.
func insertID(_ messageID: String) -> String {
  if messageID.isEmpty { return UUID().uuidString.lowercased() }
  if isAccepted(messageID) { return messageID }
  var hash = sha1(namespace + Array(messageID.utf8))
  hash[6] = (hash[6] & 0x0f) | 0x50
  hash[8] = (hash[8] & 0x3f) | 0x80
  let hex = hash[0..<16].map { String(format: "%02x", $0) }.joined()
  var out = ""
  for (i, c) in hex.enumerated() {
    if [8, 12, 16, 20].contains(i) { out.append("-") }
    out.append(c)
  }
  return out
}

/// At most 36 ASCII letters, digits and dashes, and not a placeholder Mixpanel rejects.
private func isAccepted(_ s: String) -> Bool {
  guard s.utf8.count <= 36 else { return false }
  let allowed = s.utf8.allSatisfy { c in
    (c >= 0x30 && c <= 0x39) || (c >= 0x41 && c <= 0x5a) || (c >= 0x61 && c <= 0x7a) || c == 0x2d
  }
  return allowed && !invalidIDs.contains(s.lowercased())
}

/// SHA-1 (RFC 3174), which is how UUID version 5 is defined; it isn't used for security. Written
/// out because Foundation has no hash function on every platform the package supports.
func sha1(_ message: [UInt8]) -> [UInt8] {
  var h: [UInt32] = [0x6745_2301, 0xEFCD_AB89, 0x98BA_DCFE, 0x1032_5476, 0xC3D2_E1F0]
  var m = message
  let bitLength = UInt64(message.count) * 8
  m.append(0x80)
  while m.count % 64 != 56 { m.append(0) }
  for i in (0..<8).reversed() { m.append(UInt8(truncatingIfNeeded: bitLength >> (UInt64(i) * 8))) }

  func rotl(_ x: UInt32, _ n: UInt32) -> UInt32 { (x << n) | (x >> (32 - n)) }
  var w = [UInt32](repeating: 0, count: 80)
  for chunk in stride(from: 0, to: m.count, by: 64) {
    for i in 0..<16 {
      let j = chunk + 4 * i
      w[i] =
        UInt32(m[j]) << 24 | UInt32(m[j + 1]) << 16 | UInt32(m[j + 2]) << 8 | UInt32(m[j + 3])
    }
    for i in 16..<80 { w[i] = rotl(w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16], 1) }
    var (a, b, c, d, e) = (h[0], h[1], h[2], h[3], h[4])
    for i in 0..<80 {
      let f: UInt32
      let k: UInt32
      switch i {
      case 0..<20: (f, k) = ((b & c) | (~b & d), 0x5A82_7999)
      case 20..<40: (f, k) = (b ^ c ^ d, 0x6ED9_EBA1)
      case 40..<60: (f, k) = ((b & c) | (b & d) | (c & d), 0x8F1B_BCDC)
      default: (f, k) = (b ^ c ^ d, 0xCA62_C1D6)
      }
      let t = rotl(a, 5) &+ f &+ e &+ k &+ w[i]
      (e, d, c, b, a) = (d, c, rotl(b, 30), a, t)
    }
    h[0] = h[0] &+ a
    h[1] = h[1] &+ b
    h[2] = h[2] &+ c
    h[3] = h[3] &+ d
    h[4] = h[4] &+ e
  }
  return h.flatMap { v in (0..<4).map { UInt8(truncatingIfNeeded: v >> (24 - 8 * UInt32($0))) } }
}
