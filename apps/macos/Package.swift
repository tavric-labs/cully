// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "CullyMac",
    platforms: [.macOS("13.0")],
    targets: [
        .target(name: "CullyCore", path: "Sources/CullyCore"),
        .executableTarget(name: "Cully", dependencies: ["CullyCore"], path: "Sources/Cully"),
        .testTarget(name: "CullyCoreTests", dependencies: ["CullyCore"], path: "Tests/CullyCoreTests"),
    ]
)
