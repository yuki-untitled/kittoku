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
    var listTab = 0 // 0: 区間, 1: 字幕

    // 画面だけの状態
    var selectedSeg: Int?
    var join = false
    var format = "same"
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
        guard !busy else { return }
        let p = NSOpenPanel()
        p.title = t("dlg.open_ts")
        p.allowsMultipleSelection = false
        if p.runModal() == .OK, let u = p.url { open(u) }
    }

    /// 録画を開く（解析は Go の仕事として進め、終わったら表示を作り直す）。仕様: docs/spec/gui.md#ファイルを開く
    func open(_ url: URL) {
        guard !busy else { return }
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
        NSApp.mainWindow?.title = path.map { ($0 as NSString).lastPathComponent + " - kittoku" } ?? "kittoku"
    }

    private func applyState(_ s: [String: Any]) {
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
        strip = s["strip"] as? [Int] ?? []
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

    func goTo(_ i: Int) { if send(["op": "goTo", "pos": i]) { schedulePreview() } }
    func step(_ d: Int) { if send(["op": "step", "d": d]) { schedulePreview() } }
    func jumpKey(_ d: Int) { if send(["op": "jumpKey", "d": d]) { schedulePreview() } }
    func seek(_ t: Double) {
        let before = cur
        if send(["op": "seek", "t": t]), cur != before { schedulePreview() }
    }

    func setIn() { send(["op": "setIn"]) }
    func setOut() { send(["op": "setOut"]) }
    func addSeg() { send(["op": "addSeg"]) }
    func delSeg() {
        if let i = selectedSeg { send(["op": "delSeg", "index": i]) }
    }
    func clearSegs() { send(["op": "clearSegs"]) }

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
        let want = strip.filter { $0 >= 0 && thumbs[StripKey(smart: smartNow, pos: $0)] == nil }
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

    func goToCaption(_ i: Int) { if send(["op": "captionGo", "index": i]) { schedulePreview() } }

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

    func export() {
        guard isOpen, !busy else { return }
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
        startJob(["op": "export", "format": format, "out": out, "join": join]) { [weak self] r in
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
    private func startJob(_ req: [String: Any], started: [String: Any]? = nil, done: @escaping ([String: Any]) -> Void) {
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
