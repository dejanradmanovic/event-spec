// swift-tools-version:6.1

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
    // For apps on Apple platforms only. It has nothing in it on Linux.
    .library(name: "EventSpecApple", targets: ["EventSpecApple"]),
    .library(name: "EventSpecGenericHTTP", targets: ["EventSpecGenericHTTP"]),
    .library(name: "EventSpecPostHog", targets: ["EventSpecPostHog"]),
    .library(name: "EventSpecMixpanel", targets: ["EventSpecMixpanel"]),
    .library(name: "EventSpecSegment", targets: ["EventSpecSegment"]),
    .library(name: "EventSpecRudderStack", targets: ["EventSpecRudderStack"]),
    .library(name: "EventSpecGA4", targets: ["EventSpecGA4"]),
    .library(name: "EventSpecLogging", targets: ["EventSpecLogging"]),
    .library(name: "EventSpecTracing", targets: ["EventSpecTracing"]),
  ],
  // Opt-in integrations. SwiftPM fetches every unconditional dependency of a package, even for
  // apps that use none of the products needing it, so each third-party dependency is tied to a
  // trait the app enables only when it wants that integration. Nothing is enabled by default.
  traits: [
    .trait(
      name: "SwiftLog",
      description: "EventSpecLogging: the logging hook, through apple/swift-log"
    ),
    .trait(
      name: "DistributedTracing",
      description:
        "EventSpecTracing: the tracing hook, through apple/swift-distributed-tracing (OpenTelemetry through swift-otel)"
    ),
  ],
  dependencies: [
    // 1.6.0 is the lowest release with the API used here; SwiftPM picks the newest one the
    // consumer's toolchain can read.
    .package(url: "https://github.com/apple/swift-log.git", from: "1.6.0"),
    // 1.1.0 is the lowest release with the API used here.
    .package(url: "https://github.com/apple/swift-distributed-tracing.git", from: "1.1.0"),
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
    .target(
      name: "EventSpecApple",
      dependencies: ["EventSpecAnalytics"],
      path: "sdk/swift/Sources/EventSpecApple",
      resources: [.copy("PrivacyInfo.xcprivacy")]
    ),
    .target(
      name: "EventSpecGenericHTTP",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecGenericHTTP"
    ),
    .target(
      name: "EventSpecPostHog",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecPostHog"
    ),
    .target(
      name: "EventSpecMixpanel",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecMixpanel"
    ),
    .target(
      name: "EventSpecSegment",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecSegment"
    ),
    .target(
      name: "EventSpecRudderStack",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecRudderStack"
    ),
    .target(
      name: "EventSpecGA4",
      dependencies: ["EventSpecAnalytics", "EventSpecHTTP"],
      path: "sdk/swift/Sources/EventSpecGA4"
    ),
    .target(
      name: "EventSpecLogging",
      dependencies: [
        "EventSpecAnalytics",
        .product(name: "Logging", package: "swift-log", condition: .when(traits: ["SwiftLog"])),
      ],
      path: "sdk/swift/Sources/EventSpecLogging"
    ),
    .target(
      name: "EventSpecTracing",
      dependencies: [
        "EventSpecAnalytics", "EventSpecHTTP",
        .product(
          name: "Tracing", package: "swift-distributed-tracing",
          condition: .when(traits: ["DistributedTracing"])),
      ],
      path: "sdk/swift/Sources/EventSpecTracing"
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
    .testTarget(
      name: "EventSpecAppleTests",
      dependencies: ["EventSpecApple", "EventSpecServerProvider", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecAppleTests"
    ),
    .testTarget(
      name: "EventSpecGenericHTTPTests",
      dependencies: ["EventSpecGenericHTTP", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecGenericHTTPTests"
    ),
    .testTarget(
      name: "EventSpecPostHogTests",
      dependencies: ["EventSpecPostHog", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecPostHogTests"
    ),
    .testTarget(
      name: "EventSpecMixpanelTests",
      dependencies: ["EventSpecMixpanel", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecMixpanelTests"
    ),
    .testTarget(
      name: "EventSpecSegmentTests",
      dependencies: ["EventSpecSegment", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecSegmentTests"
    ),
    .testTarget(
      name: "EventSpecRudderStackTests",
      dependencies: ["EventSpecRudderStack", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecRudderStackTests"
    ),
    .testTarget(
      name: "EventSpecGA4Tests",
      dependencies: ["EventSpecGA4", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecGA4Tests"
    ),
    .testTarget(
      name: "EventSpecLoggingTests",
      dependencies: [
        "EventSpecLogging", "EventSpecAnalytics",
        .product(name: "Logging", package: "swift-log", condition: .when(traits: ["SwiftLog"])),
      ],
      path: "sdk/swift/Tests/EventSpecLoggingTests"
    ),
    .testTarget(
      name: "EventSpecTracingTests",
      dependencies: [
        "EventSpecTracing", "EventSpecAnalytics", "EventSpecServerProvider",
        .product(
          name: "Tracing", package: "swift-distributed-tracing",
          condition: .when(traits: ["DistributedTracing"])),
        .product(
          name: "InMemoryTracing", package: "swift-distributed-tracing",
          condition: .when(traits: ["DistributedTracing"])),
      ],
      path: "sdk/swift/Tests/EventSpecTracingTests"
    ),
  ]
)
