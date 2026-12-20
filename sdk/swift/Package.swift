// swift-tools-version:6.0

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
    .library(name: "EventSpecAnalytics", targets: ["EventSpecAnalytics"])
  ],
  targets: [
    .target(name: "EventSpecAnalytics"),
    .testTarget(name: "EventSpecAnalyticsTests", dependencies: ["EventSpecAnalytics"]),
  ]
)
