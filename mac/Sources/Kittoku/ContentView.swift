// Mac 版のメイン画面。並びは Windows 版と同じ（上から: ファイル・プレビュー・一覧・位置・タイムライン・操作・区間・書き出し）。
// 仕様: docs/spec/gui.md
import SwiftUI
import UniformTypeIdentifiers

struct ContentView: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        @Bindable var m = m
        VStack(alignment: .leading, spacing: 8) {
            header
            PreviewPane()
                .frame(minHeight: 160, maxHeight: .infinity)
            if m.showThumbs {
                ThumbStrip().frame(height: 78)
            }
            positionRow
            TimelineView().frame(height: 56)
            controls
            selectionRow
            segmentList
            exportRow
            ProgressView(value: m.progress).progressViewStyle(.linear)
            Text(m.status).font(.callout).lineLimit(1).truncationMode(.tail)
        }
        .padding(12)
        .frame(minWidth: 900, minHeight: 700)
        .disabled(false)
        .onDrop(of: [.fileURL], isTargeted: nil) { providers in
            // ドロップで開く。仕様: docs/spec/gui.md#ファイルを開く
            guard let p = providers.first else { return false }
            _ = p.loadObject(ofClass: URL.self) { url, _ in
                if let url { Task { @MainActor in m.open(url) } }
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
            Text(m.isOpen ? m.posText : "").font(.title3.bold()).monospacedDigit()
            Spacer()
            Toggle(m.t("smart.toggle"), isOn: Binding(get: { m.smart }, set: { m.setSmart($0) }))
                .disabled(!m.isOpen || !m.smartReason.isEmpty || m.busy)
                .help(m.smartReason)
        }
    }

    private var controls: some View {
        HStack {
            // 仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
            Button(m.t("btn.first")) { m.goTo(0) }
            Button(m.t("btn.back10")) { m.step(-10) }
            Button(m.t("btn.prev")) { m.step(-1) }
            Button(m.t("btn.next")) { m.step(1) }
            Button(m.t("btn.fwd10")) { m.step(10) }
            Button(m.t("btn.last")) { m.goTo(m.end) }
            Divider().frame(height: 20)
            Button(m.t("btn.set_in")) { m.setIn() }
            Button(m.t("btn.set_out")) { m.setOut() }
            Button(m.t("btn.add_seg")) { m.addSeg() }
            Spacer()
        }
        .disabled(!m.isOpen)
    }

    private var selectionRow: some View {
        HStack {
            Text(m.isOpen ? m.selText : "").font(.callout).lineLimit(1).truncationMode(.tail)
            Spacer()
            Picker("", selection: Binding(get: { m.remove }, set: { m.setMode($0) })) {
                Text(m.t("radio.keep")).tag(false)
                Text(m.t("radio.remove")).tag(true)
            }
            .pickerStyle(.segmented)
            .fixedSize()
            .disabled(!m.isOpen || m.busy)
        }
    }

    private var segmentList: some View {
        @Bindable var m = m
        return HStack(alignment: .top) {
            List(m.segs, selection: $m.selectedSeg) { s in
                Text(s.text).monospacedDigit().tag(s.id)
            }
            .frame(height: 96)
            .border(Color.secondary.opacity(0.3))
            VStack {
                Button(m.t("btn.del_seg")) { m.delSeg() }.disabled(m.selectedSeg == nil)
                Button(m.t("btn.clear_segs")) { m.clearSegs() }.disabled(m.segs.isEmpty)
            }
            .frame(width: 110)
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
            Picker("", selection: $m.format) {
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

/// 現在位置の静止画。プレーヤーで再生したときと同じ縦横比で出す（Go 側で縦横比を直してある）。
/// 仕様: docs/spec/preview.md#現在位置のプレビュー
struct PreviewPane: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        ZStack {
            Color(white: 0.07)
            if let img = m.preview {
                Image(decorative: img, scale: 1).resizable().aspectRatio(contentMode: .fit)
            } else {
                Text(message).foregroundStyle(Color(white: 0.67)).multilineTextAlignment(.center).padding()
            }
        }
    }

    private var message: String {
        guard m.path != nil else { return m.t("preview.drop") }
        return m.ffmpeg.isEmpty ? m.t("preview.no_ffmpeg") : m.t("preview.loading")
    }
}

/// サムネイル一覧: 現在位置と前後のキーフレーム。クリックでその位置へ。
/// 仕様: docs/spec/preview.md#サムネイル一覧
struct ThumbStrip: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        if m.isOpen && m.ffmpeg.isEmpty {
            Text(m.t("preview.no_ffmpeg")).foregroundStyle(.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            HStack(spacing: 6) {
                ForEach(Array(cells.enumerated()), id: \.offset) { k, p in
                    cell(k: k, pos: p)
                }
            }
        }
    }

    private var cells: [Int] { m.strip.isEmpty ? Array(repeating: -1, count: 7) : m.strip }

    @ViewBuilder
    private func cell(k: Int, pos: Int) -> some View {
        let current = k == cells.count / 2 && pos >= 0
        ZStack {
            Color(white: 0.24)
            if pos >= 0 {
                Color(white: 0.07).padding(3)
                if let img = m.thumb(pos) {
                    Image(decorative: img, scale: 1).resizable().aspectRatio(contentMode: .fit).padding(3)
                }
            }
        }
        .overlay(current ? RoundedRectangle(cornerRadius: 0).stroke(Color.orange, lineWidth: 3) : nil)
        .contentShape(Rectangle())
        .onTapGesture { if pos >= 0 { m.goTo(pos) } }
    }
}
