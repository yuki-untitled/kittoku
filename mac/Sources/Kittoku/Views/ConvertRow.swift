import SwiftUI

/// MP4 に変換するときの、かんたん設定の行（コーデック・画質・解像度と、コーデックの特徴）。
/// 「MP4（変換・容量削減）」を選んだときだけ出す。
/// 仕様: docs/spec/convert.md#かんたん設定既定の画面
struct ConvertRow: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        @Bindable var m = m
        HStack {
            Text(m.t("label.convert"))
            Picker("", selection: $m.codec) {
                ForEach(["h264", "hevc", "av1"], id: \.self) { Text(m.t("codec." + $0)).tag($0) }
            }
            .labelsHidden().frame(width: 140)
            Picker("", selection: $m.quality) {
                ForEach(["high", "standard", "small"], id: \.self) { Text(m.t("quality." + $0)).tag($0) }
            }
            .labelsHidden().frame(width: 110)
            Picker("", selection: $m.hd720) {
                Text(m.t("res.orig")).tag(false)
                Text(m.t("res.720")).tag(true)
            }
            .labelsHidden().frame(width: 120)
            Text(m.t("codec." + m.codec + "_note")).font(.callout).foregroundStyle(.secondary).lineLimit(1).truncationMode(.tail)
            Spacer()
        }
        .disabled(m.busy)
    }
}
