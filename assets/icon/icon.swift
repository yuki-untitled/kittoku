// kittoku のアプリアイコン（はさみでフィルムを切る絵）を描いて、1024×1024 の PNG にする。
// 使い方: swift assets/icon/icon.swift <mac|windows> <出力.png>   （tools/mkicons.sh が使う）
// 仕様: docs/spec/release.md#アプリアイコン
import AppKit
import CoreGraphics

let forWindows = CommandLine.arguments[1] == "windows"
let outPath = CommandLine.arguments[2]
let S: CGFloat = 1024

func color(_ hex: UInt32, _ a: CGFloat = 1) -> CGColor {
    CGColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255, blue: CGFloat(hex & 0xFF) / 255, alpha: a)
}

/// 地（角の丸い正方形）。Mac は 1024 の中に 824 で影を付ける（macOS のアイコンの決まり）。
/// Windows は描く全体を広げて余白を無くし、影は付けない
func plate(_ c: CGContext, _ top: UInt32, _ bottom: UInt32) {
    let r = CGRect(x: 100, y: 100, width: 824, height: 824)
    let path = CGPath(roundedRect: r, cornerWidth: 185, cornerHeight: 185, transform: nil)
    c.saveGState()
    if !forWindows { c.setShadow(offset: CGSize(width: 0, height: -10), blur: 28, color: color(0x000000, 0.3)) }
    c.addPath(path); c.setFillColor(color(bottom)); c.fillPath()
    c.restoreGState()
    c.saveGState()
    c.addPath(path); c.clip()
    let g = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(), colors: [color(top), color(bottom)] as CFArray, locations: [0, 1])!
    c.drawLinearGradient(g, start: CGPoint(x: 200, y: r.maxY), end: CGPoint(x: 820, y: r.minY), options: [])
    c.restoreGState()
}

func rr(_ r: CGRect, _ rad: CGFloat) -> CGPath { CGPath(roundedRect: r, cornerWidth: rad, cornerHeight: rad, transform: nil) }

/// 塗りと縁取り（ステッカー風にするときは line > 0）
func shape(_ c: CGContext, _ p: CGPath, fill: CGColor, line: CGFloat = 0, lineColor: CGColor = color(0x3A1D10)) {
    if line > 0 {
        c.addPath(p); c.setStrokeColor(lineColor); c.setLineWidth(line); c.setLineJoin(.round); c.strokePath()
    }
    c.addPath(p); c.setFillColor(fill); c.fillPath()
}

/// フィルムの片側（中心から dir の向きに伸びる）
func film(_ c: CGContext, center: CGPoint, angle: CGFloat, dir: CGFloat, w: CGFloat, h: CGFloat,
          base: CGColor, hole: CGColor, line: CGFloat, frameColor: CGColor?) {
    c.saveGState()
    c.translateBy(x: center.x, y: center.y); c.rotate(by: angle)
    let r = dir < 0 ? CGRect(x: -w, y: -h / 2, width: w, height: h) : CGRect(x: 0, y: -h / 2, width: w, height: h)
    shape(c, rr(r, 26), fill: base, line: line)
    let hw: CGFloat = h * 0.15, hh: CGFloat = h * 0.13, gap: CGFloat = h * 0.12
    var x = r.minX + gap
    while x + hw < r.maxX - gap / 2 {
        c.addPath(rr(CGRect(x: x, y: r.maxY - h * 0.09 - hh, width: hw, height: hh), 7)); c.setFillColor(hole); c.fillPath()
        c.addPath(rr(CGRect(x: x, y: r.minY + h * 0.09, width: hw, height: hh), 7)); c.setFillColor(hole); c.fillPath()
        x += hw + gap
    }
    if let fc = frameColor { // コマ（映像の窓）
        let fw = (r.width - gap * 3) / 2
        for i in 0..<2 {
            let fr = CGRect(x: r.minX + gap + CGFloat(i) * (fw + gap), y: r.minY + h * 0.3, width: fw, height: h * 0.4)
            c.addPath(rr(fr, 10)); c.setFillColor(fc); c.fillPath()
        }
    }
    c.restoreGState()
}

/// 開いたはさみ（支点を中心に、刃は下向き。open は開きの角度）
func scissors(_ c: CGContext, at p: CGPoint, angle: CGFloat, scale k: CGFloat, open: CGFloat,
              blade: CGColor, handle: CGColor, handle2: CGColor, line: CGFloat, pin: CGColor) {
    c.saveGState()
    c.translateBy(x: p.x, y: p.y); c.rotate(by: angle); c.scaleBy(x: k, y: k)
    for (i, s) in ([1.0, -1.0] as [CGFloat]).enumerated() {
        c.saveGState(); c.rotate(by: s * open)
        let b = CGMutablePath() // 丸みのある刃
        b.move(to: CGPoint(x: -26, y: 20))
        b.addLine(to: CGPoint(x: 26, y: 20))
        b.addQuadCurve(to: CGPoint(x: 4, y: -320), control: CGPoint(x: 34, y: -200))
        b.addQuadCurve(to: CGPoint(x: -18, y: 20), control: CGPoint(x: -14, y: -160))
        b.closeSubpath()
        shape(c, b, fill: blade, line: line)
        // 持ち手（太い輪）
        let ring = CGRect(x: -72, y: 110, width: 144, height: 160)
        let neck = rr(CGRect(x: -20, y: 10, width: 40, height: 120), 18)
        shape(c, neck, fill: i == 0 ? handle : handle2, line: line)
        let rp = CGMutablePath(); rp.addEllipse(in: ring); rp.addEllipse(in: ring.insetBy(dx: 36, dy: 36))
        if line > 0 {
            c.addPath(rp); c.setStrokeColor(color(0x3A1D10)); c.setLineWidth(line); c.strokePath()
        }
        c.addPath(rp); c.setFillColor(i == 0 ? handle : handle2); c.fillPath(using: .evenOdd)
        c.restoreGState()
    }
    c.setFillColor(pin); c.fillEllipse(in: CGRect(x: -17, y: 3, width: 34, height: 34))
    c.restoreGState()
}

/// 切ったときの「キラッ」とした線
func sparks(_ c: CGContext, at p: CGPoint, col: CGColor, len: CGFloat) {
    c.saveGState()
    c.setStrokeColor(col); c.setLineWidth(22); c.setLineCap(.round)
    for a in [-0.5, 0.0, 0.5] as [CGFloat] {
        let d = CGPoint(x: sin(a), y: -cos(a))
        c.move(to: CGPoint(x: p.x + d.x * 40, y: p.y + d.y * 40))
        c.addLine(to: CGPoint(x: p.x + d.x * (40 + len), y: p.y + d.y * (40 + len)))
    }
    c.strokePath()
    c.restoreGState()
}

let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(S), pixelsHigh: Int(S), bitsPerSample: 8, samplesPerPixel: 4,
                           hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
let ctx = NSGraphicsContext(bitmapImageRep: rep)!
NSGraphicsContext.current = ctx
let c = ctx.cgContext
if forWindows { // 824 の地を、1024 の端から 16 の所まで広げる
    let k = (S - 32) / 824
    c.translateBy(x: 16 - 100 * k, y: 16 - 100 * k)
    c.scaleBy(x: k, y: k)
}
plate(c, 0xFFB03B, 0xFF4F6E)
film(c, center: CGPoint(x: 480, y: 395), angle: 0.14, dir: -1, w: 300, h: 210, base: color(0xFFFFFF), hole: color(0xFF6A4D), line: 0, frameColor: color(0xFFE0C2))
film(c, center: CGPoint(x: 570, y: 375), angle: -0.12, dir: 1, w: 300, h: 210, base: color(0xFFFFFF), hole: color(0xFF6A4D), line: 0, frameColor: color(0xFFE0C2))
sparks(c, at: CGPoint(x: 525, y: 300), col: color(0xFFF3A8), len: 70)
scissors(c, at: CGPoint(x: 525, y: 610), angle: 0.1, scale: 1.0, open: 0.34,
         blade: color(0xFFFFFF), handle: color(0x2E2A6B), handle2: color(0x2E2A6B), line: 0, pin: color(0xFFB03B))

ctx.flushGraphics()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: outPath))
