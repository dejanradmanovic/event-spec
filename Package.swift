// swift-tools-version:6.0

// The manifest lives at the repository root so Swift Package Manager can resolve the package
// from this repo's URL and its `v{version}` tags. The sources stay under sdk/swift/.

import PackageDescription

let package = Package(
  name: "EventSpecAnalytics",
  platforms: [
    .macOS(.v10_15),
    .iOS(.v13),
    .tvOS(.v13),
    .watchOS(.v6),
  ],
  products: [
    .library(name: "EventSpecAnalytics", targets: ["EventSpecAnalytics"]),
    .library(name: "EventSpecAmplitude", targets: ["EventSpecAmplitude"]),
    .library(name: "EventSpecServerProvider", targets: ["EventSpecServerProvider"]),
  ],
  targets: [
    .target(name: "EventSpecAnalytics", path: "sdk/swift/Sources/EventSpecAnalytics"),
    // Transport, retry, rate limiting, proxy rewriting and JSON coercion shared by the HTTP
    // providers. Not a product: its public types reach users through the providers, which
    // re-export it.
    .target(
      name: "EventSpecHTTP",
      dependencies: ["EventSpecAnalytics"],
      path: "sdk/swift/Sources/EventSpecHTTP"
    ),
    .target(
      name: "EventSpecAmplitude",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecAmplitude"
    ),
    .target(
      name: "EventSpecServerProvider",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecServerProvider"
    ),
    .testTarget(
      name: "EventSpecAnalyticsTests",
      dependencies: ["EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecAnalyticsTests"
    ),
    .testTarget(
      name: "EventSpecHTTPTests",
      dependencies: ["EventSpecHTTP", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecHTTPTests"
    ),
    .testTarget(
      name: "EventSpecAmplitudeTests",
      dependencies: ["EventSpecAmplitude", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecAmplitudeTests"
    ),
    .testTarget(
      name: "EventSpecServerProviderTests",
      dependencies: ["EventSpecServerProvider", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecServerProviderTests"
    ),
  ]
)
