// AppModel の字幕の読み込み・一覧・移動。仕様: docs/spec/captions.md
import AppKit
import SwiftUI

extension AppModel {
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
}
