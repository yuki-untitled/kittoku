// AppModel の画面の中での再生。仕様: docs/spec/playback.md
import AppKit
import SwiftUI

extension AppModel {
    // MARK: 再生（仕様: docs/spec/playback.md）

    var playing: Bool { player != nil }
    var displayT: Double { playing ? playT : curT }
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
    func updatePlayAt(_ t: Double) {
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
}
