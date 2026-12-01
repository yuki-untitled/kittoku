// AppModel のプレビュー・サムネイル一覧・ホイールと横スワイプ。仕様: docs/spec/preview.md
import AppKit
import SwiftUI

extension AppModel {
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
    func loadStrip(smart smartNow: Bool) {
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

    /// スクロールの量をためて、一定の量ごとに ← / → と同じだけ動く（受け取ったら true）。
    /// 内容が左（上）へ動く向き（左へスワイプ・ホイールを下へ）で、後ろへ進む。
    /// トラックパッドは、ジェスチャーの始めに縦か横かを決め、横のときだけ動かす（斜めの動きで縦と横が混ざらないように）。
    func onScroll(_ e: NSEvent) -> Bool {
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
    func checkFormat() -> Bool {
        guard let r = try? Bridge.call(["op": "formatCheck", "format": format]), let reason = r["reason"] as? String else { return true }
        alert = AlertInfo(message: reason)
        if let to = r["switchTo"] as? String { format = to }
        return false
    }

    /// 書き出しの要求（出力形式・保存先・別ファイル / 結合と、MP4 のかんたん設定）。
    func exportRequest(_ op: String, out: String) -> [String: Any] {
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

    func runExport(_ out: String) {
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
}
