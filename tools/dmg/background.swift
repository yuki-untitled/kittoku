// dmg の窓の背景（アプリから Applications フォルダへの矢印と、案内の文）を描く。
// 使い方: swift tools/dmg/background.swift <出力フォルダ>   → bg.png（1 倍）と bg@2x.png（2 倍）
// 置き場所は tools/dmg/settings.py の座標と合わせる（窓の中身 660×480。上の段の中心 y=180、区切り線 y=285、下の段 y=375）。
// 仕様: docs/spec/release.md#mac-版
import AppKit

let out = CommandLine.arguments[1]
let W: CGFloat = 660, H: CGFloat = 480

for scale in [1, 2] {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(W) * scale, pixelsHigh: Int(H) * scale, bitsPerSample: 8,
                               samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    rep.size = NSSize(width: W, height: H)
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    // 地: 明るいクリームから淡いピンク（アイコンの色に合わせる）
    NSGradient(starting: NSColor(red: 1, green: 0.97, blue: 0.92, alpha: 1), ending: NSColor(red: 1, green: 0.92, blue: 0.91, alpha: 1))!
        .draw(in: NSRect(x: 0, y: 0, width: W, height: H), angle: -90)
    // 上の段の矢印（Finder の座標は上が 0 なので、ここでは y を反転して置く）
    let y = H - 180
    let accent = NSColor(red: 1, green: 0.43, blue: 0.36, alpha: 1)
    let shaft = NSBezierPath()
    shaft.move(to: NSPoint(x: 262, y: y)); shaft.line(to: NSPoint(x: 384, y: y))
    shaft.lineWidth = 10; shaft.lineCapStyle = .round
    shaft.setLineDash([0.1, 20], count: 2, phase: 0)
    accent.setStroke(); shaft.stroke()
    let head = NSBezierPath()
    head.move(to: NSPoint(x: 380, y: y + 24)); head.line(to: NSPoint(x: 410, y: y)); head.line(to: NSPoint(x: 380, y: y - 24))
    head.lineWidth = 10; head.lineCapStyle = .round; head.lineJoinStyle = .round
    head.stroke()
    // 案内の文
    let para = NSMutableParagraphStyle(); para.alignment = .center
    let ja: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 17, weight: .semibold),
                                             .foregroundColor: NSColor(red: 0.29, green: 0.16, blue: 0.13, alpha: 1), .paragraphStyle: para]
    let en: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 13),
                                             .foregroundColor: NSColor(red: 0.45, green: 0.32, blue: 0.29, alpha: 1), .paragraphStyle: para]
    ("kittoku を Applications フォルダへドラッグしてください" as NSString).draw(in: NSRect(x: 0, y: H - 62, width: W, height: 26), withAttributes: ja)
    ("Drag kittoku to the Applications folder" as NSString).draw(in: NSRect(x: 0, y: H - 84, width: W, height: 20), withAttributes: en)
    // 下の段との区切り
    NSColor(red: 0.29, green: 0.16, blue: 0.13, alpha: 0.12).setFill()
    NSRect(x: 60, y: H - 285, width: W - 120, height: 1).fill()
    NSGraphicsContext.current?.flushGraphics()
    let name = scale == 1 ? "bg.png" : "bg@2x.png"
    try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: "\(out)/\(name)"))
}
