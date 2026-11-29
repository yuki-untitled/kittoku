// swift-tools-version:5.9
// Mac 版の画面（SwiftUI）。Go の core は mac/build.sh が作る build/libkittoku.a を使う。
// 仕様: docs/spec/gui.md
import PackageDescription

let package = Package(
    name: "Kittoku",
    platforms: [.macOS(.v14)],
    targets: [
        .systemLibrary(name: "CKittoku", path: "Sources/CKittoku"),
        .executableTarget(
            name: "Kittoku",
            dependencies: ["CKittoku"],
            path: "Sources/Kittoku",
            linkerSettings: [.unsafeFlags(["-L", "build"]), .linkedLibrary("resolv")]
        ),
    ]
)
