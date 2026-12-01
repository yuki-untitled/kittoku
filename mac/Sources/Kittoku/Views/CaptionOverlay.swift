// 字幕を、テレビと同じ見た目（位置・大きさ・色・背景・縁取り・ルビ・囲み・下線・外字の絵）でプレビューに重ねる。
// 配置は Go（core/captions/captions_b24.go）が決め、ここは字幕の画面を映像の範囲に合わせて拡大・縮小して描くだけ。
// 仕様: docs/spec/captions.md#プレビューに重ねる
import SwiftUI

struct CaptionChar {
    let x, y, w, h: Double
    let gx, gy, gw, gh: Double
    let text: String
    let glyph: CGImage?
    let fg, bg, stroke: Color
    let bgAlpha, strokeAlpha: Double
    let underline: Bool
    let enclosure: Int
}

struct CaptionScreen {
    let planeW, planeH: Double
    let chars: [CaptionChar]

    init?(_ v: Any?) {
        guard let d = v as? [String: Any], let pw = d["PlaneW"] as? Double, let ph = d["PlaneH"] as? Double, pw > 0, ph > 0 else { return nil }
        planeW = pw
        planeH = ph
        chars = (d["Chars"] as? [[String: Any]] ?? []).map { c in
            func n(_ k: String) -> Double { c[k] as? Double ?? 0 }
            func rgba(_ k: String) -> [Double] { (c[k] as? [Double]) ?? [0, 0, 0, 0] }
            func color(_ v: [Double]) -> Color { Color(red: v[0] / 255, green: v[1] / 255, blue: v[2] / 255, opacity: v[3] / 255) }
            let fg = rgba("FG"), bg = rgba("BG"), st = rgba("Stroke")
            return CaptionChar(x: n("X"), y: n("Y"), w: n("W"), h: n("H"), gx: n("GX"), gy: n("GY"), gw: n("GW"), gh: n("GH"),
                               text: c["Text"] as? String ?? "", glyph: Self.glyphImage(c["Glyph"], fg: fg),
                               fg: color(fg), bg: color(bg), stroke: color(st), bgAlpha: bg[3], strokeAlpha: st[3],
                               underline: c["Underline"] as? Bool ?? false, enclosure: c["Enclosure"] as? Int ?? 0)
        }
    }

    /// 外字の絵（濃さ）を、文字の色の画像にする。
    private static func glyphImage(_ v: Any?, fg: [Double]) -> CGImage? {
        guard let g = v as? [String: Any], let w = g["W"] as? Int, let h = g["H"] as? Int, w > 0, h > 0,
              let b64 = g["Alpha"] as? String, let alpha = Data(base64Encoded: b64), alpha.count >= w * h else { return nil }
        var px = [UInt8](repeating: 0, count: w * h * 4)
        for (i, a) in alpha.prefix(w * h).enumerated() {
            let al = Double(a) * fg[3] / 255
            px[i * 4 + 0] = UInt8(fg[0] * al / 255)
            px[i * 4 + 1] = UInt8(fg[1] * al / 255)
            px[i * 4 + 2] = UInt8(fg[2] * al / 255)
            px[i * 4 + 3] = UInt8(al)
        }
        guard let provider = CGDataProvider(data: Data(px) as CFData) else { return nil }
        return CGImage(width: w, height: h, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: w * 4,
                       space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
                       provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
    }
}

struct CaptionOverlay: View {
    let screen: CaptionScreen
    let imageSize: CGSize?

    var body: some View {
        Canvas { ctx, size in
            // 映像の表示されている範囲（静止画が無ければ 16:9 で当てはめる）
            let iw = imageSize?.width ?? 16, ih = imageSize?.height ?? 9
            let fit = min(size.width / iw, size.height / ih)
            let vw = iw * fit, vh = ih * fit
            let ox = (size.width - vw) / 2, oy = (size.height - vh) / 2
            let sx = vw / screen.planeW, sy = vh / screen.planeH
            let line = max(1, sy)
            for c in screen.chars {
                let box = CGRect(x: ox + c.x * sx, y: oy + c.y * sy, width: c.w * sx, height: c.h * sy)
                if c.bgAlpha > 0 {
                    ctx.fill(Path(box), with: .color(c.bg))
                }
                let g = CGRect(x: box.minX + c.gx * sx, y: box.minY + c.gy * sy, width: c.gw * sx, height: c.gh * sy)
                if let img = c.glyph {
                    ctx.draw(Image(decorative: img, scale: 1), in: g)
                } else if !c.text.isEmpty {
                    drawText(&ctx, c, in: g)
                }
                if c.underline || c.enclosure & 1 != 0 {
                    ctx.fill(Path(CGRect(x: box.minX, y: box.maxY - line, width: box.width, height: line)), with: .color(c.fg))
                }
                if c.enclosure & 2 != 0 {
                    ctx.fill(Path(CGRect(x: box.maxX - line, y: box.minY, width: line, height: box.height)), with: .color(c.fg))
                }
                if c.enclosure & 4 != 0 {
                    ctx.fill(Path(CGRect(x: box.minX, y: box.minY, width: box.width, height: line)), with: .color(c.fg))
                }
                if c.enclosure & 8 != 0 {
                    ctx.fill(Path(CGRect(x: box.minX, y: box.minY, width: line, height: box.height)), with: .color(c.fg))
                }
            }
        }
        .allowsHitTesting(false)
    }

    /// 1 文字を枠 g の中央に描く。幅の狭い枠（中型など）の全角の文字は、横を詰める。縁取りの色があれば縁取りを付ける。
    private func drawText(_ ctx: inout GraphicsContext, _ c: CaptionChar, in g: CGRect) {
        let font = Font.custom("Hiragino Sans", size: g.height * 0.92).weight(.semibold)
        let wide = (c.text.unicodeScalars.first?.value ?? 0) >= 0x2E80
        let squeeze = wide && g.width < g.height * 0.8 ? g.width / g.height : 1
        let center = CGPoint(x: g.midX, y: g.midY)
        func draw(_ color: Color, dx: Double, dy: Double) {
            let t = ctx.resolve(Text(c.text).font(font).foregroundColor(color))
            ctx.drawLayer { l in
                l.translateBy(x: center.x + dx, y: center.y + dy)
                l.scaleBy(x: squeeze, y: 1)
                l.draw(t, at: .zero, anchor: .center)
            }
        }
        if c.strokeAlpha > 0 {
            let d = max(1, g.height / 18)
            for (dx, dy) in [(-d, 0.0), (d, 0), (0, -d), (0, d), (-d, -d), (d, d), (-d, d), (d, -d)] {
                draw(c.stroke, dx: dx, dy: dy)
            }
        }
        draw(c.fg, dx: 0, dy: 0)
    }
}
