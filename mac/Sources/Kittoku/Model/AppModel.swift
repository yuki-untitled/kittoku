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

    var job: Int?
    var previewTask: Task<Void, Never>?
    var stripTask: Task<Void, Never>?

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

    static func parseFormats(_ v: Any?) -> [OutFormat] {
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

    func applyFile(_ f: [String: Any]) {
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

    var stripSize: (Double, Double, Double) = (0, 0, 0)
    var stripReq: (Double, Double, Double)?

    /// 字幕の検索欄に移る（⌘F）。CaptionList が、この値が変わったら検索欄にフォーカスを移す。
    var focusSearchRequest = 0
    /// 再生中の時刻（再生していなければ現在位置の時刻）。タイムラインの線と位置の表示に使う。
    var playT = 0.0
    var player: Player?
    var playTask: Task<Void, Never>?
    var playAsked = -1.0 // 最後に playAt を問い合わせた時刻
    /// 再生中のサムネイル一覧を滑らかに流すための情報: 右から入ってくる 1 枚と、中央のキーフレームから次のキーフレームまでの時刻。
    var stripAfter = -1
    /// 位置を動かしたときに、サムネイル一覧を滑らかに流すためのずらす量（枠の数。0 へ向けて動かす）。
    /// 仕様: docs/spec/preview.md#サムネイル一覧
    var stripShift = 0.0
    /// トラックパッドで横にスワイプしている途中の、指の動きに合わせたずらす量（枠の数。-1〜1）
    var scrollPartial = 0.0
    @ObservationIgnored var swipeStepping = false

    /// 一覧に並べる位置を変える。位置を動かしたときは、新しい中央の絵が元いた所から中央へ滑らかに動くようにする
    /// （トラックパッドのスワイプで動いたときは、指の動きに合わせてもう動いているので、ここでは動かさない）。
    func setStrip(_ newStrip: [Int]) {
        defer { strip = newStrip }
        guard !playing, !swipeStepping, newStrip.count == strip.count, newStrip != strip else { return }
        let mid = newStrip.count / 2
        guard newStrip[mid] >= 0, let i = strip.firstIndex(of: newStrip[mid]) else { return }
        stripShift += Double(i - mid)
        DispatchQueue.main.async {
            withAnimation(.easeOut(duration: 0.2)) { self.stripShift = 0 }
        }
    }
    var stripT0 = 0.0
    var stripT1 = 0.0

    // MARK: ホイール・横スワイプ（仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位）

    /// マウスがサムネイル一覧かタイムラインの上にあるか（ホイール・横スワイプで位置を動かす）。
    @ObservationIgnored var scrollHover = false
    @ObservationIgnored var scrollAcc = 0.0
    @ObservationIgnored var scrollAxis: Bool? // トラックパッドの 1 回のジェスチャーの向き（true: 横）
    @ObservationIgnored var scrollProbe = (0.0, 0.0) // 向きを決めるまでにためた縦横の量
    @ObservationIgnored var scrollMonitor: Any?

    /// サムネイル一覧・タイムラインの上でのホイールと、トラックパッドの横スワイプを受け取る。
    func installScrollMonitor() {
        guard scrollMonitor == nil else { return }
        scrollMonitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] e in
            guard let self, self.scrollHover, self.isOpen else { return e }
            return self.onScroll(e) ? nil : e
        }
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
