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
  ],
  targets: [
    .target(name: "EventSpecAnalytics", path: "sdk/swift/Sources/EventSpecAnalytics"),
    .target(
      name: "EventSpecAmplitude",
      dependencies: ["EventSpecAnalytics"],
      path: "sdk/swift/Sources/EventSpecAmplitude"
    ),
    .testTarget(
      name: "EventSpecAnalyticsTests",
      dependencies: ["EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecAnalyticsTests"
    ),
    .testTarget(
      name: "EventSpecAmplitudeTests",
      dependencies: ["EventSpecAmplitude", "EventSpecAnalytics"],
      path: "sdk/swift/Tests/EventSpecAmplitudeTests"
    ),
  ]
)
