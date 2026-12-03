// 由桌面带界面版的应用图标（lemon-note-service/cmd/lemon-note-gui/build/appicon.png）生成 iOS 应用图标：
// iOS 要求不透明的方图（系统自己切圆角），这里把原图的深色底铺满整张图，再把原图居中画上去。
// 用法：swift lemon-note-mobile/scripts/make-ios-icon.swift <源 png> <输出 png>
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

let args = CommandLine.arguments
guard args.count == 3, let src = CGImageSourceCreateWithURL(URL(fileURLWithPath: args[1]) as CFURL, nil),
      let img = CGImageSourceCreateImageAtIndex(src, 0, nil) else { print("用法：make-ios-icon.swift <源> <输出>"); exit(1) }
let n = 1024
let ctx = CGContext(data: nil, width: n, height: n, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                    bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
ctx.setFillColor(CGColor(srgbRed: 0x20 / 255.0, green: 0x22 / 255.0, blue: 0x27 / 255.0, alpha: 1))
ctx.fill(CGRect(x: 0, y: 0, width: n, height: n))
// 原图四角是透明圆角，放大 1.12 倍让圆角落到画布外
let s = CGFloat(n) * 1.12
ctx.draw(img, in: CGRect(x: (CGFloat(n) - s) / 2, y: (CGFloat(n) - s) / 2, width: s, height: s))
let out = ctx.makeImage()!
let dst = CGImageDestinationCreateWithURL(URL(fileURLWithPath: args[2]) as CFURL, UTType.png.identifier as CFString, 1, nil)!
CGImageDestinationAddImage(dst, out, nil)
CGImageDestinationFinalize(dst)
print("已生成 \(args[2])")
