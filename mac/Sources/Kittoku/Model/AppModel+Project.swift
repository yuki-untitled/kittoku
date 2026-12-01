// プロジェクトファイルの保存・読み込みと、未保存の変更の確認（Mac 版）。
// 仕様: docs/spec/project-file.md
import AppKit
import UniformTypeIdentifiers

extension AppModel {
    private static let projectType = UTType(filenameExtension: "ktk") ?? .json

    /// ウィンドウのタイトル: プロジェクト（無ければ録画）の名前と、未保存の印（*）。
    /// 仕様: docs/spec/project-file.md#未保存の変更
    func updateTitle() {
        let name = (projPath ?? path).map { ($0 as NSString).lastPathComponent }
        var title = name.map { $0 + " - kittoku" } ?? "kittoku"
        if dirty { title = "*" + title }
        for w in NSApp.windows where w.identifier?.rawValue.contains("main") ?? false { w.title = title }
    }

    /// モード・区間リスト・出力の設定が変わったときに呼ぶ（現在位置や選択範囲では呼ばない）。
    func markDirty() {
        guard isOpen, !dirty else { return }
        dirty = true
        updateTitle()
    }

    /// 未保存の変更があれば、保存するかを尋ねる。続けてよければ true（「保存しない」も true）。
    /// 仕様: docs/spec/project-file.md#未保存の変更
    func confirmDiscard() -> Bool {
        guard dirty, isOpen else { return true }
        let a = NSAlert()
        a.messageText = t("msg.unsaved")
        a.alertStyle = .warning
        a.addButton(withTitle: t("mac.yes"))
        a.addButton(withTitle: t("mac.no"))
        a.addButton(withTitle: t("mac.cancel"))
        switch a.runModal() {
        case .alertFirstButtonReturn: return saveProject(as: false)
        case .alertSecondButtonReturn:
            dirty = false // 保存しないと決めたので、閉じるときにもう一度は尋ねない
            return true
        default: return false
        }
    }

    /// いまの区間と出力の設定をプロジェクトに保存する。as なら保存先を必ず尋ねる。保存できたら true。
    /// 仕様: docs/spec/project-file.md#保存
    @discardableResult
    func saveProject(as: Bool) -> Bool {
        guard isOpen, let src = path else {
            alert = AlertInfo(message: t("msg.nothing_to_save"))
            return false
        }
        var dest = projPath
        if `as` || dest == nil {
            let p = NSSavePanel()
            p.title = t("dlg.save_project")
            p.allowedContentTypes = [Self.projectType]
            let base = projPath ?? ((src as NSString).deletingPathExtension + ".ktk")
            p.directoryURL = URL(fileURLWithPath: (base as NSString).deletingLastPathComponent)
            p.nameFieldStringValue = (base as NSString).lastPathComponent
            guard p.runModal() == .OK, let u = p.url else { return false }
            dest = u.path
        }
        guard let dest else { return false }
        do {
            _ = try Bridge.call(["op": "saveProject", "path": dest, "format": format, "join": join,
                                 "codec": codec, "quality": quality, "hd720": hd720])
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return false
        }
        projPath = dest
        dirty = false
        updateTitle()
        return true
    }

    /// 「プロジェクトを開く」。
    func chooseProject() {
        guard !busy, confirmDiscard() else { return }
        let p = NSOpenPanel()
        p.title = t("dlg.open_project")
        p.allowedContentTypes = [Self.projectType]
        if p.runModal() == .OK, let u = p.url { openProject(u) }
    }

    /// ドロップ・Finder から開いたもの: .ktk ならプロジェクト、それ以外は録画として開く。
    func openAny(_ url: URL) {
        guard !busy, confirmDiscard() else { return }
        if url.pathExtension.lowercased() == "ktk" {
            openProject(url)
        } else {
            open(url)
        }
    }

    /// プロジェクトを読み、元ファイルを探して照合し、開いてから区間と設定を戻す。
    /// 仕様: docs/spec/project-file.md#読み込み
    func openProject(_ url: URL) {
        guard !busy else { return }
        stopPlayback()
        let r: [String: Any]
        do {
            r = try Bridge.call(["op": "loadProject", "path": url.path])
        } catch {
            alert = AlertInfo(message: error.localizedDescription) // 読めない新しい形式なら、更新を促す文
            return
        }
        var src = r["source"] as? String ?? ""
        var relocated = false
        if src.isEmpty { // 見つからなければ、元ファイルの場所を選んでもらう
            let a = NSAlert()
            a.messageText = r["missing"] as? String ?? ""
            a.alertStyle = .warning
            a.runModal()
            let p = NSOpenPanel()
            p.title = t("dlg.pick_source")
            guard p.runModal() == .OK, let u = p.url else { return }
            src = u.path
            relocated = true
        }
        do {
            let c = try Bridge.call(["op": "checkSource", "path": src])
            if let w = c["warning"] as? String {
                let a = NSAlert()
                a.messageText = w
                a.alertStyle = .warning
                a.addButton(withTitle: "OK")
                a.addButton(withTitle: t("mac.cancel"))
                guard a.runModal() == .alertFirstButtonReturn else { return }
            }
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return
        }
        open(URL(fileURLWithPath: src)) { [weak self] in
            self?.applyProject(url.path, relocated: relocated)
        }
    }

    /// 開いた録画に、プロジェクトの区間・モード・出力の設定を戻す。スマートカットのプロジェクトは、
    /// フレームの一覧を読んでから戻す。
    private func applyProject(_ proj: String, relocated: Bool) {
        let r: [String: Any]
        do {
            r = try Bridge.call(["op": "applyProject"])
        } catch {
            alert = AlertInfo(message: error.localizedDescription)
            return
        }
        if r["job"] != nil {
            startJob(["op": "applyProject"], started: r) { [weak self] res in
                if res["error"] == nil { self?.applyProject(proj, relocated: relocated) }
            }
            return
        }
        if let s = r["state"] as? [String: Any] { applyState(s) }
        if let o = r["output"] as? [String: Any] {
            if let f = o["format"] as? String, formats.contains(where: { $0.id == f }) { format = f }
            join = o["join"] as? Bool ?? join
            if let c = o["codec"] as? String, !c.isEmpty { codec = c }
            if let q = o["quality"] as? String, !q.isEmpty { quality = q }
            hd720 = o["hd720"] as? Bool ?? false
        }
        thumbs = [:]
        goTo(0)
        projPath = proj
        dirty = relocated // 元ファイルの場所を選び直したら、保存し直せるように未保存にする
        updateTitle()
    }
}
