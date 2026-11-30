// Mac 版の画面の状態。編集の状態そのものは Go（internal/editor）が持ち、ここは表示用の写しと、画面の操作をつなぐ。
// 仕様: docs/spec/gui.md
import AppKit
import Observation
import SwiftUI

struct Segment: Identifiable, Hashable {
    let id: Int
    let a: Int, b: Int
    let ta: Double, tb: Double
    let text: String
}

struct OutFormat: Identifiable, Hashable {
    let id: String
    let label: String
}

@MainActor
@Observable
final class AppModel {
    // 文言（いまの言語）
    var strings: [String: String] = [:]
    var lang = "ja"
    var ffmpeg = ""
    var formats: [OutFormat] = []

    // 開いている録画
    var path: String?
    var duration = 0.0
    var keyTimes: [Double] = []
    var infoText = ""
    var smartReason = ""

    // 編集の状態（Go から写す）
    var cur = 0
    var end = 0
    var inB = 0
    var outB = 0
    var curT = 0.0
    var inT = 0.0
    var outT = 0.0
    var segs: [Segment] = []
    var remove = false
    var smart = false
    var posText = ""
    var selText = ""
    var strip: [Int] = []
    // 字幕（仕様: docs/spec/captions.md）
    var caption = ""
    var screen: CaptionScreen?
    var captionIdx = -1
    var captionsLoaded = false
    var captionItems: [CaptionItem] = []
    var captionQuery = "" {
        didSet { refreshCaptionList() }
    }
    var showCaptions = true

    // 画面だけの状態
    var selectedSeg: Int?
    // 出力の設定。変えたら、プロジェクトの未保存の変更にする（仕様: docs/spec/project-file.md#未保存の変更）
    var join = false { didSet { if join != oldValue { markDirty() } } }
    var format = "same" { didSet { if format != oldValue { markDirty() } } }
    // MP4 に変換するときの、かんたん設定。仕様: docs/spec/convert.md#かんたん設定既定の画面
    var codec = "h264" { didSet { if codec != oldValue { markDirty() } } }
    var quality = "standard" { didSet { if quality != oldValue { markDirty() } } }
    var hd720 = false { didSet { if hd720 != oldValue { markDirty() } } }
    // プロジェクト（仕様: docs/spec/project-file.md）
    var projPath: String?
    var dirty = false
    var busy = false
    var progress = 0.0
    var status = ""
    var preview: CGImage?
    var previewLoading = false
    var showThumbs = true
    var thumbs: [StripKey: CGImage] = [:]
    var alert: AlertInfo?

    private var job: Int?
    private var previewTask: Task<Void, Never>?
    private var stripTask: Task<Void, Never>?

    struct AlertInfo: Identifiable {
        let id = UUID()
        let message: String
    }

    struct CaptionItem: Identifiable, Hashable {
        let id: Int
        let text: String
    }

    struct StripKey: Hashable {
        let smart: Bool
        let pos: Int
    }

    var isOpen: Bool { path != nil && !keyTimes.isEmpty }

    init() {
        let d = UserDefaults.standard
        let saved = d.string(forKey: "lang") ?? ""
        // 保存した選択が無ければ、OS の表示言語（日本語なら日本語、それ以外は英語）。仕様: docs/spec/i18n.md#最初に表示する言語
        let os = (Locale.preferredLanguages.first ?? "").hasPrefix("ja") ? "ja" : "en"
        let bundle = Bundle.main.executableURL?.deletingLastPathComponent().path ?? ""
        let r = try? Bridge.call(["op": "init", "lang": saved.isEmpty ? os : saved, "bundle": bundle])
        lang = r?["lang"] as? String ?? "ja"
        ffmpeg = r?["ffmpeg"] as? String ?? ""
        formats = Self.parseFormats(r?["formats"])
        strings = Bridge.strings()
        showThumbs = !d.bool(forKey: "hideThumbs")
        showCaptions = !d.bool(forKey: "hideCaptions")
        status = t("status.idle")
    }

    /// 文言。{0} などの差し込みは args で埋める。
    func t(_ key: String, _ args: Any...) -> String {
        var s = strings[key] ?? key
        for (i, a) in args.enumerated() {
            s = s.replacingOccurrences(of: "{\(i)}", with: "\(a)")
        }
        return s
    }

    private static func parseFormats(_ v: Any?) -> [OutFormat] {
        ((v as? [[String: String]]) ?? []).map { OutFormat(id: $0["id"] ?? "", label: $0["label"] ?? "") }
    }

    // MARK: 言語

    /// 言語を切り替え、選択を保存し、再起動せずに文言を入れ替える。仕様: docs/spec/i18n.md#切り替え
    func setLanguage(_ code: String) {
        guard code != lang, let r = try? Bridge.call(["op": "setLang", "lang": code]) else { return }
        lang = r["lang"] as? String ?? code
        formats = Self.parseFormats(r["formats"])
        UserDefaults.standard.set(lang, forKey: "lang")
        strings = Bridge.strings()
        if !busy { status = t("status.idle") }
        if isOpen {
            if let f = try? Bridge.call(["op": "file"]) { applyFile(f) }
        }
    }

    // MARK: 開く

    func chooseFile() {
        guard !busy, confirmDiscard() else { return }
        let p = NSOpenPanel()
        p.title = t("dlg.open_ts")
        p.allowsMultipleSelection = false
        if p.runModal() == .OK, let u = p.url { open(u) }
    }

    /// 録画を開く（解析は Go の仕事として進め、終わったら表示を作り直す）。開き終わったら then を呼ぶ。
    /// 仕様: docs/spec/gui.md#ファイルを開く
    func open(_ url: URL, then: (() -> Void)? = nil) {
        guard !busy else { return }
        projPath = nil
        dirty = false
        stopPlayback()
        path = nil
        keyTimes = []
        segs = []
        preview = nil
        thumbs = [:]
        infoText = t("info.scanning")
        startJob(["op": "open", "path": url.path]) { [weak self] r in
            guard let self else { return }
            if let f = r["result"] as? [String: Any] {
                self.applyFile(f)
                if !self.smartReason.isEmpty { self.status = self.smartReason }
                self.stripSize = (0, 0, 0) // 新しい録画にも、いまの一覧の大きさを伝える
                if let r = self.stripReq { self.setStripLayout(width: r.0, height: r.1, gap: r.2) }
                self.goTo(0)
                self.loadCaptions()
                self.dirty = false
                self.updateTitle()
                then?()
            } else {
                self.infoText = ""
            }
        }
        path = url.path
    }

    private func applyFile(_ f: [String: Any]) {
        path = f["path"] as? String
        duration = f["duration"] as? Double ?? 0
        keyTimes = f["keyTimes"] as? [Double] ?? []
        infoText = f["info"] as? String ?? ""
        smartReason = f["smartReason"] as? String ?? ""
        if let s = f["state"] as? [String: Any] { applyState(s) }
    }

    func applyState(_ s: [String: Any]) {
        cur = s["cur"] as? Int ?? 0
        end = s["end"] as? Int ?? 0
        inB = s["in"] as? Int ?? 0
        outB = s["out"] as? Int ?? 0
        curT = s["curT"] as? Double ?? 0
        inT = s["inT"] as? Double ?? 0
        outT = s["outT"] as? Double ?? 0
        remove = s["remove"] as? Bool ?? false
        smart = s["smart"] as? Bool ?? false
        posText = s["posText"] as? String ?? ""
        selText = s["selText"] as? String ?? ""
        setStrip(s["strip"] as? [Int] ?? [])
        caption = s["caption"] as? String ?? ""
        screen = CaptionScreen(s["screen"])
        captionIdx = s["captionIdx"] as? Int ?? -1
        captionsLoaded = s["captionsLoaded"] as? Bool ?? false
        let raw = s["segs"] as? [[String: Any]] ?? []
        segs = raw.enumerated().map { i, g in
            Segment(id: i, a: g["A"] as? Int ?? 0, b: g["B"] as? Int ?? 0,
                    ta: g["TA"] as? Double ?? 0, tb: g["TB"] as? Double ?? 0, text: g["Text"] as? String ?? "")
        }
        if let s = selectedSeg, s >= segs.count { selectedSeg = nil }
    }

    /// 編集の操作を送り、返った状態を写す。失敗したら警告を出す。
    @discardableResult
    func send(_ req: [String: Any]) -> Bool {
        guard isOpen else { return false }
        do {
            applyState(try Bridge.call(req))
            return true
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return false
        }
    }

    // MARK: 位置の移動（仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位）

    // 再生中に位置を動かす操作をしたら、再生を止めてから（止めた位置を基準に）動かす。仕様: docs/spec/playback.md#再生と停止
    func goTo(_ i: Int) { stopPlayback(); if send(["op": "goTo", "pos": i]) { schedulePreview() } }
    func step(_ d: Int) { stopPlayback(); if send(["op": "step", "d": d]) { schedulePreview() } }
    func jumpKey(_ d: Int) { stopPlayback(); if send(["op": "jumpKey", "d": d]) { schedulePreview() } }
    func seek(_ t: Double) {
        stopPlayback()
        let before = cur
        if send(["op": "seek", "t": t]), cur != before { schedulePreview() }
    }

    func setIn() { send(["op": "setIn"]) }
    func setOut() { send(["op": "setOut"]) }
    func addSeg() { if send(["op": "addSeg"]) { markDirty() } }
    func delSeg() {
        if let i = selectedSeg, send(["op": "delSeg", "index": i]) { markDirty() }
    }
    func clearSegs() { if send(["op": "clearSegs"]) { markDirty() } }

    /// 「残す区間」「消す区間」を切り替える。区間があれば、反転するか消すかを尋ねる。
    /// 書き出し方は、モードの既定（消す区間は結合、残す区間は別ファイル）に選び直す。
    /// 仕様: docs/spec/remove-mode.md#モードの切り替え
    func setMode(_ toRemove: Bool) {
        guard toRemove != remove, isOpen, !busy else { return }
        var invert = false
        if !segs.isEmpty {
            let a = NSAlert()
            a.messageText = t("msg.mode_switch")
            a.alertStyle = .warning
            a.addButton(withTitle: t("mac.yes"))
            a.addButton(withTitle: t("mac.no"))
            a.addButton(withTitle: t("mac.cancel"))
            switch a.runModal() {
            case .alertFirstButtonReturn: invert = true
            case .alertSecondButtonReturn: invert = false
            default: return
            }
        }
        if send(["op": "setMode", "remove": toRemove, "invert": invert]) {
            join = toRemove
            markDirty()
        }
    }

    // MARK: スマートカット（仕様: docs/spec/smart-cut.md#有効化と位置の指定）

    func setSmart(_ on: Bool) {
        guard isOpen, !busy, on != smart else { return }
        do {
            let r = try Bridge.call(["op": "smart", "on": on])
            if r["job"] != nil {
                // フレームの一覧を読んでから、もう一度オンにする
                startJob(["op": "smart", "on": true], started: r) { [weak self] res in
                    if res["error"] == nil { self?.setSmart(true) }
                }
                return
            }
            applyState(r)
            thumbs = [:]
            schedulePreview()
        } catch {
            status = error.localizedDescription
        }
    }

    // MARK: プレビュー（仕様: docs/spec/preview.md）

    /// 位置を続けて動かしている間は待ち、止まってから取得する。新しい位置に動いたら、前の取得は捨てる。
    func schedulePreview() {
        previewTask?.cancel()
        stripTask?.cancel()
        guard isOpen, !ffmpeg.isEmpty else { return }
        let pos = cur, smartNow = smart
        previewLoading = true
        previewTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, let self else { return }
            let img = await Self.grab(pos: pos, width: 1280)
            guard !Task.isCancelled else { return }
            self.previewLoading = false
            if let img { self.preview = img }
            self.loadStrip(smart: smartNow)
        }
    }

    /// 一覧のうち、まだ取得していないサムネイルを 1 枚ずつ取得する。
    private func loadStrip(smart smartNow: Bool) {
        guard showThumbs else { return }
        // 現在位置（中央）から外側の順に取得する（再生中に一覧が進んでも、中央が先に出る）
        let mid = strip.count / 2
        let want = (strip.indices.sorted { abs($0 - mid) < abs($1 - mid) }.map { strip[$0] } + [stripAfter])
            .filter { $0 >= 0 && thumbs[StripKey(smart: smartNow, pos: $0)] == nil }
        if thumbs.count > 300 { thumbs = [:] }
        stripTask = Task { [weak self] in
            for p in want {
                guard !Task.isCancelled else { return }
                if let img = await Self.grab(pos: p, width: 384) {
                    self?.thumbs[StripKey(smart: smartNow, pos: p)] = img
                }
            }
        }
    }

    /// 映像の表示の縦横比（幅 / 高さ）。プレビューを取得するまでは 16:9 とみなす。
    var videoAspect: Double {
        guard let p = preview, p.height > 0 else { return 16.0 / 9 }
        return Double(p.width) / Double(p.height)
    }

    private var stripSize: (Double, Double, Double) = (0, 0, 0)
    private var stripReq: (Double, Double, Double)?

    /// サムネイル一覧の大きさを Go に伝え、並べる数を決め直す。増えた分のサムネイルを取得する。
    /// 仕様: docs/spec/preview.md#サムネイル一覧
    func setStripLayout(width: Double, height: Double, gap: Double) {
        guard width > 0, height > 0 else { return }
        stripReq = (width, height, gap)
        guard isOpen else { return }
        let key = (width.rounded(), height.rounded(), videoAspect)
        guard key != stripSize else { return }
        stripSize = key
        let before = strip.count
        send(["op": "stripLayout", "w": width, "h": height, "aspect": videoAspect, "gap": gap])
        if strip.count != before { loadStrip(smart: smart) }
    }

    func setThumb(_ pos: Int, _ img: CGImage) { thumbs[StripKey(smart: smart, pos: pos)] = img }

    func thumb(_ pos: Int) -> CGImage? { thumbs[StripKey(smart: smart, pos: pos)] }

    // MARK: 字幕（仕様: docs/spec/captions.md）

    /// 字幕を読む。読んでいる間も、ほかの操作は止めない。
    func loadCaptions() {
        captionItems = []
        guard let r = try? Bridge.call(["op": "loadCaptions"]), let id = r["job"] as? Int else { return }
        Task { [weak self] in
            while true {
                guard let p = try? Bridge.call(["op": "poll", "id": id]) else { return }
                if p["done"] as? Bool == true { break }
                try? await Task.sleep(for: .milliseconds(200))
            }
            guard let self else { return }
            self.send(["op": "state"])
            self.refreshCaptionList()
        }
    }

    func refreshCaptionList() {
        guard isOpen, let r = try? Bridge.call(["op": "captionList", "query": captionQuery]) else { return }
        let items = r["items"] as? [[String: Any]] ?? []
        captionItems = items.map { CaptionItem(id: $0["i"] as? Int ?? 0, text: $0["text"] as? String ?? "") }
    }

    func goToCaption(_ i: Int) { stopPlayback(); if send(["op": "captionGo", "index": i]) { schedulePreview() } }

    /// 前（d < 0）/ 次（d > 0）の字幕の位置へ移る（↑ / ↓）。仕様: docs/spec/captions.md#字幕の一覧から移動
    func stepCaption(_ d: Int) {
        guard isOpen else { return }
        let before = cur
        stopPlayback()
        if send(["op": "captionStep", "d": d]), cur != before { schedulePreview() }
    }

    /// 字幕の検索欄に移る（⌘F）。CaptionList が、この値が変わったら検索欄にフォーカスを移す。
    var focusSearchRequest = 0
    func focusCaptionSearch() { focusSearchRequest += 1 }

    func toggleCaptions() {
        showCaptions.toggle()
        UserDefaults.standard.set(!showCaptions, forKey: "hideCaptions")
    }

    func toggleThumbs() {
        showThumbs.toggle()
        UserDefaults.standard.set(!showThumbs, forKey: "hideThumbs")
        if showThumbs { loadStrip(smart: smart) }
    }

    /// ffmpeg で静止画を取り出す（Go 側で ffmpeg を待つ間、画面は止めない）。
    nonisolated static func grab(pos: Int, width: Int) async -> CGImage? {
        await Task.detached(priority: .userInitiated) {
            guard let r = try? Bridge.call(["op": "preview", "pos": pos, "width": width]),
                  let w = r["w"] as? Int, let h = r["h"] as? Int,
                  let b64 = r["rgb"] as? String, let data = Data(base64Encoded: b64),
                  let provider = CGDataProvider(data: data as CFData)
            else { return nil }
            return CGImage(width: w, height: h, bitsPerComponent: 8, bitsPerPixel: 24, bytesPerRow: w * 3,
                           space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGBitmapInfo(rawValue: 0),
                           provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
        }.value
    }

    // MARK: 書き出し（仕様: docs/spec/gui.md#書き出し）

    /// 現在位置から外部プレーヤーで再生する。ffplay → mpv → VLC の順に探し、無ければ OS の既定のアプリで開く。
    /// 仕様: docs/spec/gui.md#外部プレーヤーで確認
    func openExternalPlayer() {
        guard isOpen, let path else { return }
        stopPlayback()
        let t = String(format: "%.3f", curT)
        let fm = FileManager.default
        for dir in ["/opt/homebrew/bin", "/usr/local/bin"] {
            for (name, args) in [("ffplay", ["-ss", t, path]), ("mpv", ["--start=" + t, path])] where fm.isExecutableFile(atPath: dir + "/" + name) {
                let p = Process()
                p.executableURL = URL(fileURLWithPath: dir + "/" + name)
                p.arguments = args
                if (try? p.run()) != nil { return }
            }
        }
        if fm.fileExists(atPath: "/Applications/VLC.app") {
            let p = Process()
            p.executableURL = URL(fileURLWithPath: "/usr/bin/open")
            p.arguments = ["-a", "VLC", path, "--args", "--start-time=" + t]
            if (try? p.run()) != nil { return }
        }
        NSWorkspace.shared.open(URL(fileURLWithPath: path))
    }

    // MARK: 再生（仕様: docs/spec/playback.md）

    var playing: Bool { player != nil }
    /// 再生中の時刻（再生していなければ現在位置の時刻）。タイムラインの線と位置の表示に使う。
    var playT = 0.0
    var displayT: Double { playing ? playT : curT }
    private var player: Player?
    private var playTask: Task<Void, Never>?
    private var playAsked = -1.0 // 最後に playAt を問い合わせた時刻
    /// 再生中のサムネイル一覧を滑らかに流すための情報: 右から入ってくる 1 枚と、中央のキーフレームから次のキーフレームまでの時刻。
    var stripAfter = -1
    /// 位置を動かしたときに、サムネイル一覧を滑らかに流すためのずらす量（枠の数。0 へ向けて動かす）。
    /// 仕様: docs/spec/preview.md#サムネイル一覧
    var stripShift = 0.0
    /// トラックパッドで横にスワイプしている途中の、指の動きに合わせたずらす量（枠の数。-1〜1）
    var scrollPartial = 0.0
    @ObservationIgnored private var swipeStepping = false

    /// 一覧に並べる位置を変える。位置を動かしたときは、新しい中央の絵が元いた所から中央へ滑らかに動くようにする
    /// （トラックパッドのスワイプで動いたときは、指の動きに合わせてもう動いているので、ここでは動かさない）。
    private func setStrip(_ newStrip: [Int]) {
        defer { strip = newStrip }
        guard !playing, !swipeStepping, newStrip.count == strip.count, newStrip != strip else { return }
        let mid = newStrip.count / 2
        guard newStrip[mid] >= 0, let i = strip.firstIndex(of: newStrip[mid]) else { return }
        stripShift += Double(i - mid)
        DispatchQueue.main.async {
            withAnimation(.easeOut(duration: 0.2)) { self.stripShift = 0 }
        }
    }
    private var stripT0 = 0.0
    private var stripT1 = 0.0
    /// 再生中に、一覧を左へずらす量（枠 1 つ分を 1 とする）。再生していなければ 0。
    var stripFrac: Double {
        guard playing, stripT1 > stripT0 else { return 0 }
        return min(max((playT - stripT0) / (stripT1 - stripT0), 0), 1)
    }

    var canPlay: Bool { isOpen && !ffmpeg.isEmpty && !busy }

    func togglePlay() { playing ? stopPlayback() : startPlayback() }

    /// 現在位置の時刻から、映像と音声を再生する。
    func startPlayback() {
        guard canPlay, !playing, cur < end else { return }
        previewTask?.cancel()
        stripTask?.cancel()
        let t = curT
        // 取り出す大きさ: 映像の縦横比で、高さ 540（字幕の画面と同じくらい）
        let h = 540.0, w = (h * videoAspect).rounded()
        guard let info = try? Bridge.call(["op": "playArgs", "t": t, "w": w, "h": h]),
              let p = Player(ffmpeg: ffmpeg, info: info, start: t) else { return }
        do {
            try p.run()
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return
        }
        player = p
        playT = t
        playAsked = -1
        playTask = Task { [weak self] in
            while let self, let p = self.player, !Task.isCancelled {
                let now = p.now
                let (img, ended) = p.frame(at: now)
                if let img { self.preview = img }
                self.playT = now
                self.updatePlayAt(now)
                if ended {
                    self.stopPlayback(atEnd: true)
                    return
                }
                try? await Task.sleep(for: .milliseconds(8))
            }
        }
    }

    /// 再生を止め、止めた時刻に最も近い位置を現在位置にする（終わりまで再生したら末尾）。
    func stopPlayback(atEnd: Bool = false) {
        guard let p = player else { return }
        let t = p.now
        p.stop()
        player = nil
        playTask?.cancel()
        playTask = nil
        stripAfter = -1
        if atEnd {
            if send(["op": "goTo", "pos": end]) { schedulePreview() }
        } else if send(["op": "seek", "t": t]) {
            schedulePreview()
        }
    }

    /// 再生中の時刻の字幕と、サムネイル一覧に並べる位置を、0.1 秒ごと（と、次のキーフレームを越えたとき）に問い合わせる。
    /// 一覧は、再生の時刻に合わせて横に滑らかに流す（stripFrac）。
    /// 仕様: docs/spec/playback.md#再生と停止
    private func updatePlayAt(_ t: Double) {
        guard abs(t - playAsked) >= 0.1 || (stripT1 > stripT0 && t >= stripT1),
              let r = try? Bridge.call(["op": "playAt", "t": t]) else { return }
        playAsked = t
        screen = CaptionScreen(r["screen"])
        // 字幕の欄も、再生している時刻の字幕を強調して上下中央に出す（ContentView の onChange でスクロール）
        if let ci = r["caption"] as? Int, ci != captionIdx { captionIdx = ci }
        stripT0 = r["t0"] as? Double ?? 0
        stripT1 = r["t1"] as? Double ?? 0
        let after = r["after"] as? Int ?? -1
        if let st = r["strip"] as? [Int], st != strip || after != stripAfter {
            strip = st
            stripAfter = after
            stripTask?.cancel()
            loadStrip(smart: smart)
        }
    }

    // MARK: ホイール・横スワイプ（仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位）

    /// マウスがサムネイル一覧かタイムラインの上にあるか（ホイール・横スワイプで位置を動かす）。
    @ObservationIgnored var scrollHover = false
    @ObservationIgnored private var scrollAcc = 0.0
    @ObservationIgnored private var scrollAxis: Bool? // トラックパッドの 1 回のジェスチャーの向き（true: 横）
    @ObservationIgnored private var scrollProbe = (0.0, 0.0) // 向きを決めるまでにためた縦横の量
    @ObservationIgnored private var scrollMonitor: Any?

    /// サムネイル一覧・タイムラインの上でのホイールと、トラックパッドの横スワイプを受け取る。
    func installScrollMonitor() {
        guard scrollMonitor == nil else { return }
        scrollMonitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] e in
            guard let self, self.scrollHover, self.isOpen else { return e }
            return self.onScroll(e) ? nil : e
        }
    }

    /// スクロールの量をためて、一定の量ごとに ← / → と同じだけ動く（受け取ったら true）。
    /// 内容が左（上）へ動く向き（左へスワイプ・ホイールを下へ）で、後ろへ進む。
    /// トラックパッドは、ジェスチャーの始めに縦か横かを決め、横のときだけ動かす（斜めの動きで縦と横が混ざらないように）。
    private func onScroll(_ e: NSEvent) -> Bool {
        let unit = 24.0 // トラックパッドで 1 つ動く量（ポイント）。ホイールは 1 目盛りで 1 つ
        var d: Double
        if e.hasPreciseScrollingDeltas { // トラックパッド・Magic Mouse
            if e.phase == .began || e.phase == .mayBegin {
                scrollAcc = 0
                scrollAxis = nil
                scrollProbe = (0, 0)
            }
            if !e.momentumPhase.isEmpty { return scrollAxis == true } // 指を離したあとの慣性では動かさない
            if scrollAxis == nil {
                scrollProbe.0 += abs(e.scrollingDeltaX)
                scrollProbe.1 += abs(e.scrollingDeltaY)
                guard max(scrollProbe.0, scrollProbe.1) >= 4 else { return true } // 向きが決まるまで待つ
                scrollAxis = scrollProbe.0 >= scrollProbe.1
            }
            guard scrollAxis == true else { return false } // 縦のジェスチャーでは動かさない
            d = Double(e.scrollingDeltaX)
        } else { // マウスのホイール（1 目盛りずつ）。傾けた横のホイールも同じに扱う
            d = Double(abs(e.scrollingDeltaY) >= abs(e.scrollingDeltaX) ? e.scrollingDeltaY : e.scrollingDeltaX) * unit
        }
        scrollAcc += d
        var n = 0
        while scrollAcc <= -unit { scrollAcc += unit; n += 1 }
        while scrollAcc >= unit { scrollAcc -= unit; n -= 1 }
        if n != 0 {
            swipeStepping = e.hasPreciseScrollingDeltas
            step(n)
            swipeStepping = false
        }
        // トラックパッドでは、一覧を指の動きに合わせて動かす。指を離したら、元の位置へ滑らかに戻す
        if e.hasPreciseScrollingDeltas {
            if e.phase == .ended || e.phase == .cancelled {
                scrollAcc = 0
                withAnimation(.easeOut(duration: 0.2)) { scrollPartial = 0 }
            } else {
                scrollPartial = scrollAcc / unit
            }
        }
        return true
    }

    /// 出力形式を選ぶ。MP4 を使えないとき（ffmpeg が無い・入れ替えできない映像・スマートカットがオン）は、
    /// 理由を出して、使える形式に切り替える。
    /// 仕様: docs/spec/convert.md#mp4-に入れ替え再エンコードなし
    func setFormat(_ id: String) {
        format = id
        checkFormat()
    }

    /// いまの出力形式を使えるかを確かめ、使えなければ理由を出して切り替える（使えれば true）。
    @discardableResult
    private func checkFormat() -> Bool {
        guard let r = try? Bridge.call(["op": "formatCheck", "format": format]), let reason = r["reason"] as? String else { return true }
        alert = AlertInfo(message: reason)
        if let to = r["switchTo"] as? String { format = to }
        return false
    }

    /// 書き出しの要求（出力形式・保存先・別ファイル / 結合と、MP4 のかんたん設定）。
    private func exportRequest(_ op: String, out: String) -> [String: Any] {
        ["op": op, "format": format, "out": out, "join": join, "codec": codec, "quality": quality, "hd720": hd720]
    }

    func export() {
        guard isOpen, !busy else { return }
        stopPlayback()
        guard checkFormat() else { return }
        let plan: [String: Any]
        do {
            plan = try Bridge.call(["op": "plan", "format": format])
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return
        }
        let panel = NSSavePanel()
        panel.title = t("dlg.save_dest")
        panel.nameFieldStringValue = plan["initial"] as? String ?? ""
        if let dir = plan["dir"] as? String { panel.directoryURL = URL(fileURLWithPath: dir) }
        guard panel.runModal() == .OK, let out = panel.url?.path else { return }
        do {
            let p2 = try Bridge.call(["op": "plan", "format": format, "out": out, "join": join])
            if let exist = p2["exist"] as? [String], !exist.isEmpty {
                let a = NSAlert()
                a.messageText = t("msg.overwrite", exist.joined(separator: "\n"))
                a.alertStyle = .warning
                a.addButton(withTitle: t("mac.yes"))
                a.addButton(withTitle: t("mac.no"))
                guard a.runModal() == .alertFirstButtonReturn else { return }
            }
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return
        }
        // MP4: 目安の大きさと処理時間（と、失われるものの警告）を確かめてから書き出す。仕様: docs/spec/convert.md#使い方
        if format == "mp4" || format == "mp4-remux" {
            startJob(exportRequest("estimate", out: out)) { [weak self] r in
                guard let self, let res = r["result"] as? [String: Any], let msg = res["message"] as? String else { return }
                let a = NSAlert()
                a.messageText = msg
                a.addButton(withTitle: self.t("btn.export"))
                a.addButton(withTitle: self.t("mac.cancel"))
                guard a.runModal() == .alertFirstButtonReturn else {
                    self.status = self.t("status.idle")
                    return
                }
                self.runExport(out)
            }
            return
        }
        runExport(out)
    }

    private func runExport(_ out: String) {
        startJob(exportRequest("export", out: out)) { [weak self] r in
            guard let self else { return }
            if let res = r["result"] as? [String: Any] {
                let outs = res["outs"] as? [String] ?? []
                self.status = self.t("status.done", outs.joined(separator: ", "))
                self.alert = AlertInfo(message: res["message"] as? String ?? "")
            } else {
                self.status = self.t("status.failed")
            }
        }
    }

    func cancel() {
        if let j = job { _ = try? Bridge.call(["op": "cancel", "id": j]) }
    }

    /// 書き出し中に閉じるとき: 中止して、途中のファイル（.part）が消えるまで待つ。仕様: docs/spec/gui.md#ウィンドウを閉じる
    func cancelAndWait() {
        stopPlayback()
        guard let j = job else { return }
        _ = try? Bridge.call(["op": "cancel", "id": j])
        for _ in 0..<300 {
            if let r = try? Bridge.call(["op": "poll", "id": j]), r["done"] as? Bool == true { break }
            Thread.sleep(forTimeInterval: 0.1)
        }
        job = nil
    }

    // MARK: 仕事（時間のかかる処理）

    /// Go の仕事を始め、終わるまで進み具合を問い合わせる。終わったら done を呼ぶ（失敗なら警告も出す）。
    func startJob(_ req: [String: Any], started: [String: Any]? = nil, done: @escaping ([String: Any]) -> Void) {
        let first: [String: Any]
        do {
            first = try started ?? Bridge.call(req)
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return
        }
        guard let id = first["job"] as? Int else { return }
        job = id
        busy = true
        progress = 0
        Task { [weak self] in
            while let self {
                guard let r = try? Bridge.call(["op": "poll", "id": id]) else { break }
                self.progress = r["progress"] as? Double ?? 0
                if let s = r["status"] as? String, !s.isEmpty { self.status = s }
                if r["done"] as? Bool == true {
                    self.busy = false
                    self.job = nil
                    self.progress = 0
                    if let e = r["error"] as? String {
                        self.status = self.t("status.failed")
                        if r["cancelled"] as? Bool != true { self.alert = AlertInfo(message: e) }
                    } else if self.status == r["status"] as? String {
                        self.status = self.t("status.idle")
                    }
                    done(r)
                    return
                }
                try? await Task.sleep(for: .milliseconds(100))
            }
        }
    }
}
