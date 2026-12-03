// swift-tools-version:6.0
// Lemon Note iOS / iPadOS 客户端的纯逻辑部分（docs/desktop.md §19）。
// 不依赖 UIKit：JSON、RPC 客户端、设计令牌、图标路径、绘制指令（Scene，CoreGraphics + CoreText）、分数索引、
// 块文档与行内内容、撤销栈、块同步、Markdown 简易解析、模糊匹配、LRU 缓存等。
// 同一份代码在 iOS 应用里用，也能在 macOS 上跑单元测试（swift test）。
import PackageDescription

let package = Package(
    name: "LemonNoteShared",
    platforms: [.iOS(.v16), .macOS(.v13)],
    products: [
        .library(name: "LemonNoteShared", targets: ["LemonNoteShared"]),
    ],
    targets: [
        .target(
            name: "LemonNoteShared",
            path: "Sources/LemonNoteShared",
            linkerSettings: [
                .linkedFramework("CoreGraphics"),
                .linkedFramework("CoreText"),
                .linkedFramework("ImageIO"),
            ]
        ),
        .testTarget(
            name: "LemonNoteSharedTests",
            dependencies: ["LemonNoteShared"],
            path: "Tests/LemonNoteSharedTests"
        ),
    ],
    swiftLanguageModes: [.v6]
)
