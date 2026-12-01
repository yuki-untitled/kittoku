import SwiftUI

/// 区間の欄（動画の左）: 「残す区間 / 消す区間」、選択範囲の表示、区間リスト、選択を削除・全クリア。
/// 仕様: docs/spec/gui.md#範囲と区間
/// 仕様: docs/spec/remove-mode.md#モード
struct SegmentPanel: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        @Bindable var m = m
        VStack(alignment: .leading, spacing: 6) {
            Text(m.t("tab.segments")).font(.headline)
            Picker("", selection: Binding(get: { m.remove }, set: { m.setMode($0) })) {
                Text(m.t("radio.keep")).tag(false)
                Text(m.t("radio.remove")).tag(true)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .disabled(!m.isOpen || m.busy)
            Text(m.isOpen ? m.selText.replacingOccurrences(of: "    ", with: "\n") : "")
                .font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            List(m.segs, selection: $m.selectedSeg) { s in
                Text(s.text).font(.callout).monospacedDigit().lineLimit(2).tag(s.id)
            }
            .border(Color.secondary.opacity(0.3))
            HStack {
                Button(m.t("btn.del_seg")) { m.delSeg() }.disabled(m.selectedSeg == nil)
                Button(m.t("btn.clear_segs")) { m.clearSegs() }.disabled(m.segs.isEmpty)
            }
        }
    }
}
