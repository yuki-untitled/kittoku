// AppModel の位置の移動・範囲と区間・スマートカット。仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
import AppKit
import SwiftUI

extension AppModel {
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
}
