// swift-tools-version:6.2
// Lemon Note（柠檬笔记）原生客户端 macOS 端（Swift 6 + AppKit，不用 SwiftUI、不用 WebView）。
// 全部逻辑在 Go 公共核心（lemon-note-core desktop --rpc stdio），界面经标准输入输出上的 NDJSON RPC 调用它（docs/desktop.md）。
// 开发：swift build；打包成通用二进制 .app 与 DMG：lemon-note-desktop/scripts/build-macos.sh。
import PackageDescription

let isolation: [SwiftSetting] = [
    // 界面程序几乎全部代码都在主线程：默认隔离到 MainActor，后台读管道、JSON 解析等显式标 nonisolated
    .defaultIsolation(MainActor.self),
]

let package = Package(
    name: "LemonNote",
    platforms: [.macOS(.v12)],
    products: [
        .executable(name: "LemonNote", targets: ["LemonNote"]),
    ],
    targets: [
        // 全部界面代码：Core（RPC / 模型）、Components（绘制 / Markdown / 通用控件）、Features（各功能）、App（窗口 / 菜单 / 菜单栏）
        .target(
            name: "LemonNoteKit",
            path: "Sources/LemonNoteKit",
            swiftSettings: isolation + [.unsafeFlags(["-Osize"], .when(configuration: .release))],
            linkerSettings: [
                .linkedFramework("AppKit"),
                .linkedFramework("CoreText"),
                .linkedFramework("QuartzCore"),
                .linkedFramework("PDFKit"),
                .linkedFramework("AVKit"),
                .linkedFramework("Quartz"),
            ]
        ),
        // 入口只有几行：解析参数后交给 LemonNoteKit
        .executableTarget(
            name: "LemonNote",
            dependencies: ["LemonNoteKit"],
            path: "Sources/LemonNote",
            swiftSettings: isolation + [.unsafeFlags(["-Osize"], .when(configuration: .release))]
        ),
    ]
)
