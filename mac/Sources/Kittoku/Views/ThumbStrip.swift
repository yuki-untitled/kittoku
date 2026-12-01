import SwiftUI

/// サムネイル一覧: 現在位置と前後のキーフレーム。クリックでその位置へ。
/// 仕様: docs/spec/preview.md#サムネイル一覧
struct ThumbStrip: View {
    @Environment(AppModel.self) private var m
    private let gap = 6.0

    var body: some View {
        if m.isOpen && m.ffmpeg.isEmpty {
            Text(m.t("preview.no_ffmpeg")).foregroundStyle(.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            GeometryReader { geo in
                // 映像と同じ縦横比の枠を、一覧の幅に入るだけ並べ、並び全体を中央に寄せる
                // 再生中は、右から入ってくる 1 枚を足し、再生の時刻に合わせて左へずらす（滑らかに流れる）
                let h = geo.size.height
                let cw = h * m.videoAspect
                let n = Double(cells.count)
                let x0 = (geo.size.width - (n * cw + (n - 1) * gap)) / 2
                let shown = m.playing ? cells + [m.stripAfter] : cells
                HStack(spacing: gap) {
                    ForEach(Array(shown.enumerated()), id: \.offset) { k, p in
                        cell(k: k, pos: p).frame(width: cw, height: h)
                    }
                }
                .offset(x: x0 + (m.stripShift + m.scrollPartial - m.stripFrac) * (cw + gap)) // 位置を動かしたとき・スワイプ中・再生中に滑らかに流す
                .frame(width: geo.size.width, height: h, alignment: .leading)
                .clipped()
                .onAppear { m.setStripLayout(width: geo.size.width, height: h, gap: gap) }
                .onChange(of: geo.size) { _, s in m.setStripLayout(width: s.width, height: s.height, gap: gap) }
                .onChange(of: m.videoAspect) { _, _ in m.setStripLayout(width: geo.size.width, height: h, gap: gap) }
            }
        }
    }

    private var cells: [Int] { m.strip.isEmpty ? Array(repeating: -1, count: 7) : m.strip }

    @ViewBuilder
    private func cell(k: Int, pos: Int) -> some View {
        let current = k == cells.count / 2 && pos >= 0
        ZStack {
            Color(white: pos >= 0 ? 0.07 : 0.24) // 空の枠は明るめの灰色
            if pos >= 0, let img = m.thumb(pos) {
                Image(decorative: img, scale: 1).resizable() // 枠は映像と同じ縦横比なので、余白なく収まる
            }
        }
        .overlay(current ? Rectangle().strokeBorder(Color.orange, lineWidth: 3) : nil)
        .contentShape(Rectangle())
        .onTapGesture { if pos >= 0 { m.goTo(pos) } }
    }
}
