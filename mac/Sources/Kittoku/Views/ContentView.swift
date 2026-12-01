// Mac 版のメイン画面。並びは docs/spec/gui.md#画面の並び のとおり（Windows 版と同じ）。
// 仕様: docs/spec/gui.md
import SwiftUI
import UniformTypeIdentifiers

struct ContentView: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        @Bindable var m = m
        VStack(alignment: .leading, spacing: 8) {
            header
            // 中段: 左に区間、中央に動画、右に字幕
            HStack(alignment: .top, spacing: 8) {
                SegmentPanel().frame(width: 250)
                PreviewPane().frame(maxWidth: .infinity, maxHeight: .infinity)
                CaptionList().frame(width: 270)
            }
            .frame(minHeight: 200, maxHeight: .infinity)
            if m.showThumbs {
                ThumbStrip().frame(height: 84).onHover { m.scrollHover = $0 }
            }
            positionRow
            TimelineView().frame(height: 56).onHover { m.scrollHover = $0 }
            ControlRow()
            if m.format == "mp4" {
                ConvertRow()
            }
            exportRow
            ProgressView(value: m.progress).progressViewStyle(.linear)
            Text(m.status).font(.callout).lineLimit(1).truncationMode(.tail)
        }
        .padding(12)
        .frame(minWidth: 1100, minHeight: 760)
        .onAppear { m.installScrollMonitor() }
        .onDrop(of: [.fileURL], isTargeted: nil) { providers in
            // ドロップで開く。仕様: docs/spec/gui.md#ファイルを開く
            guard let p = providers.first else { return false }
            _ = p.loadObject(ofClass: URL.self) { url, _ in
                if let url { Task { @MainActor in m.openAny(url) } }
            }
            return true
        }
        .alert(item: $m.alert) { a in
            Alert(title: Text("kittoku"), message: Text(a.message))
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Button(m.t("btn.open")) { m.chooseFile() }.disabled(m.busy)
                Text(m.path.map { ($0 as NSString).lastPathComponent } ?? m.t("label.no_file"))
                    .font(.headline).lineLimit(1).truncationMode(.middle)
            }
            Text(m.infoText).font(.callout).foregroundStyle(.secondary).lineLimit(1)
        }
    }

    private var positionRow: some View {
        HStack {
            Spacer()
            Text(m.isOpen ? (m.playing ? fmtTime(m.playT) : m.posText) : "").font(.title3.bold()).monospacedDigit()
            Spacer()
            Toggle(m.t("smart.toggle"), isOn: Binding(get: { m.smart }, set: { m.setSmart($0) }))
                .disabled(!m.isOpen || !m.smartReason.isEmpty || m.busy)
                .help(m.smartReason)
        }
    }

    private var exportRow: some View {
        @Bindable var m = m
        return HStack {
            Picker("", selection: $m.join) {
                Text(m.t("radio.separate")).tag(false)
                Text(m.t("radio.join")).tag(true)
            }
            .pickerStyle(.radioGroup)
            .horizontalRadioGroupLayout()
            .fixedSize()
            Text(m.t("label.format"))
            Picker("", selection: Binding(get: { m.format }, set: { m.setFormat($0) })) {
                ForEach(m.formats) { f in Text(f.label).tag(f.id) }
            }
            .frame(width: 260)
            Spacer()
            Button(m.t("btn.cancel")) { m.cancel() }.disabled(!m.busy)
            Button(m.t("btn.export")) { m.export() }
                .keyboardShortcut(.defaultAction)
                .disabled(!m.isOpen || m.busy)
        }
    }
}

/// 時:分:秒.ミリ秒（core.FmtTime と同じ書き方）。
func fmtTime(_ t: Double) -> String {
    let ms = Int((max(0, t) * 1000).rounded())
    return String(format: "%d:%02d:%02d.%03d", ms / 3_600_000, ms / 60000 % 60, ms / 1000 % 60, ms % 1000)
}

