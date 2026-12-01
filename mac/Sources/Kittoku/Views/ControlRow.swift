import SwiftUI

/// 操作ボタンの行: アイコンのボタンを中央にそろえる。中央に再生 / 停止。マウスを乗せると名前とキーを出す。
/// 仕様: docs/spec/gui.md#画面の並び
/// 仕様: docs/spec/playback.md#再生と停止
struct ControlRow: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        // 再生 / 停止ボタンを画面の真ん中に置き、ほかのボタンはその左右に並べる（左右の幅をそろえる）
        HStack(spacing: 6) {
            HStack(spacing: 6) {
                icon("backward.end.alt.fill", "btn.first", "Home") { m.goTo(0) }
                icon("chevron.backward.2", "btn.back10", "⇧←") { m.step(-10) }
                icon("chevron.backward", "btn.prev", "←") { m.step(-1) }
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            Button { m.togglePlay() } label: {
                Image(systemName: m.playing ? "pause.fill" : "play.fill").font(.title2).frame(width: 44, height: 30)
            }
            .help(tip(m.playing ? "btn.stop" : "btn.play", m.t("key.space")) + (m.ffmpeg.isEmpty ? "\n" + m.t("preview.no_ffmpeg") : ""))
            .disabled(!m.canPlay)
            HStack(spacing: 6) {
                icon("chevron.forward", "btn.next", "→") { m.step(1) }
                icon("chevron.forward.2", "btn.fwd10", "⇧→") { m.step(10) }
                icon("forward.end.alt.fill", "btn.last", "End") { m.goTo(m.end) }
                Spacer().frame(width: 28)
                textIcon("[", "btn.set_in", "I") { m.setIn() }
                textIcon("]", "btn.set_out", "O") { m.setOut() }
                icon("plus.rectangle.on.rectangle", "btn.add_seg", "A") { m.addSeg() }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .buttonStyle(.bordered)
        .disabled(!m.isOpen)
    }

    /// ボタンの名前（「開始に設定 (I)」のようなキーの書き添えは除く）とキー。
    private func tip(_ key: String, _ shortcut: String) -> String {
        var name = m.t(key)
        if let r = name.range(of: " (") { name = String(name[..<r.lowerBound]) }
        return "\(name)（\(shortcut)）"
    }

    private func icon(_ symbol: String, _ key: String, _ shortcut: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Image(systemName: symbol).frame(width: 26, height: 22) }.help(tip(key, shortcut))
    }

    private func textIcon(_ s: String, _ key: String, _ shortcut: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Text(s).font(.title3.bold()).frame(width: 26, height: 22) }.help(tip(key, shortcut))
    }
}
