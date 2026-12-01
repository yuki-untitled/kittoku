// AppModel の書き出し（無劣化・スマートカット・MP4）。仕様: docs/spec/gui.md#書き出し
import AppKit
import SwiftUI

extension AppModel {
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
}
