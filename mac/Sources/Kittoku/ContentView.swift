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

/// 時:分:秒.ミリ秒（core.FmtTime と同じ書き方）。
func fmtTime(_ t: Double) -> String {
    let ms = Int((max(0, t) * 1000).rounded())
    return String(format: "%d:%02d:%02d.%03d", ms / 3_600_000, ms / 60000 % 60, ms / 1000 % 60, ms % 1000)
}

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

/// 字幕の一覧: 検索欄と、開始時刻・本文。選ぶとその字幕の開始時刻へ移る。現在位置の字幕を強調する。
/// 仕様: docs/spec/captions.md#字幕の一覧から移動
struct CaptionList: View {
    @Environment(AppModel.self) private var m
    @FocusState private var searchFocused: Bool

    var body: some View {
        @Bindable var m = m
        VStack(alignment: .leading, spacing: 6) {
            Text(m.t("tab.captions")).font(.headline)
            TextField(m.t("captions.search"), text: $m.captionQuery).textFieldStyle(.roundedBorder)
                .focused($searchFocused)
                .onChange(of: m.focusSearchRequest) { _, _ in searchFocused = true }
            ScrollViewReader { proxy in
                List(m.captionItems) { c in
                    Text(c.text).lineLimit(1).monospacedDigit()
                        .fontWeight(c.id == m.captionIdx ? .bold : .regular)
                        .listRowBackground(c.id == m.captionIdx ? Color.accentColor.opacity(0.25) : Color.clear)
                        .contentShape(Rectangle())
                        .onTapGesture { m.goToCaption(c.id) }
                        .id(c.id)
                }
                .overlay {
                    if m.isOpen && m.captionsLoaded && m.captionItems.isEmpty && m.captionQuery.isEmpty {
                        Text(m.t("captions.none")).foregroundStyle(.secondary)
                    }
                }
                .onChange(of: m.captionIdx) { _, i in
                    if i >= 0 { withAnimation { proxy.scrollTo(i, anchor: .center) } }
                }
            }
            .border(Color.secondary.opacity(0.3))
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
            // 現在位置の字幕を、テレビと同じ見た目で重ねる。仕様: docs/spec/captions.md#プレビューに重ねる
            if m.showCaptions, let sc = m.screen {
                CaptionOverlay(screen: sc, imageSize: m.preview.map { CGSize(width: $0.width, height: $0.height) })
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
