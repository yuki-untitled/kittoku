// タイムライン: キーフレームの目盛り・現在位置（赤）・選択範囲（オレンジ）・区間（青。消す区間は赤系）。
// クリック・ドラッグで、指した時刻に最も近い位置へ移る。
// 仕様: docs/spec/gui.md#タイムライン
import SwiftUI

struct TimelineView: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        GeometryReader { geo in
            let x0 = 8.0, x1 = geo.size.width - 8, y0 = 14.0, y1 = geo.size.height - 14
            let d = max(m.duration, 0.001)
            let xOf = { (t: Double) in x0 + t / d * (x1 - x0) }
            Canvas { ctx, size in
                ctx.fill(Path(CGRect(x: x0 - 1, y: y0 - 1, width: x1 - x0 + 2, height: y1 - y0 + 2)), with: .color(Color(white: 0.75)))
                ctx.fill(Path(CGRect(x: x0, y: y0, width: x1 - x0, height: y1 - y0)), with: .color(Color(white: 0.91)))
                guard m.isOpen else { return }
                let segColor = m.remove ? Color(red: 1, green: 0.59, blue: 0.59) : Color(red: 0.61, green: 0.78, blue: 1)
                for s in m.segs {
                    ctx.fill(Path(CGRect(x: xOf(s.ta), y: y0, width: max(1, xOf(s.tb) - xOf(s.ta)), height: y1 - y0)), with: .color(segColor))
                }
                let ia = xOf(m.inT), ib = xOf(m.outT)
                let orange = Color(red: 0.88, green: 0.6, blue: 0)
                ctx.fill(Path(CGRect(x: ia, y: y0, width: max(1, ib - ia), height: y1 - y0)), with: .color(Color(red: 1, green: 0.82, blue: 0.48)))
                ctx.fill(Path(CGRect(x: ia, y: y0, width: 2, height: y1 - y0)), with: .color(orange))
                ctx.fill(Path(CGRect(x: ib - 1, y: y0, width: 2, height: y1 - y0)), with: .color(orange))
                // キーフレームの目盛り（近すぎるものは間引く）
                var ticks = Path()
                var last = -10.0
                for t in m.keyTimes {
                    let x = xOf(t).rounded()
                    if x - last < 2 { continue }
                    last = x
                    ticks.addRect(CGRect(x: x, y: y1 - 7, width: 1, height: 7))
                }
                ctx.fill(ticks, with: .color(Color(white: 0.43)))
                let px = xOf(m.displayT) // 再生中は再生している時刻
                let red = Color(red: 0.82, green: 0, blue: 0)
                ctx.fill(Path(CGRect(x: px - 1, y: 2, width: 2, height: size.height - 4)), with: .color(red))
                ctx.fill(Path(CGRect(x: px - 5, y: 2, width: 11, height: 6)), with: .color(red))
            }
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0).onChanged { v in
                guard m.isOpen else { return }
                let t = (v.location.x - x0) / (x1 - x0) * d
                m.seek(min(max(t, 0), d))
            })
        }
    }
}
