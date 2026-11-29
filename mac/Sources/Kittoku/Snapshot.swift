// 開発用: 環境変数 KITTOKU_SNAPSHOT="録画のパス|秒|出力.png" で起動すると、その時刻のプレビュー欄（字幕を含む）を
// PNG に書き出して終了する。画面を撮れない環境で、字幕の見た目を確かめるため（captions.md の受入基準 4-2 の確認の補助）。
import AppKit
import SwiftUI

@MainActor
enum Snapshot {
    static func runIfRequested(_ m: AppModel) {
        guard let spec = ProcessInfo.processInfo.environment["KITTOKU_SNAPSHOT"] else { return }
        let parts = spec.components(separatedBy: "|")
        guard parts.count == 3, let t = Double(parts[1]) else { exit(2) }
        m.open(URL(fileURLWithPath: parts[0]))
        Task {
            while !m.isOpen || m.busy { try? await Task.sleep(for: .milliseconds(100)) }
            m.loadCaptions()
            while !m.captionsLoaded { try? await Task.sleep(for: .milliseconds(100)); m.send(["op": "state"]) }
            m.seek(t)
            m.preview = await AppModel.grab(pos: m.cur, width: 1920)
            // サムネイル一覧も描く（幅 1280・高さ 84 の一覧に入るだけ）
            m.setStripLayout(width: 1280, height: 84, gap: 6)
            for p in m.strip where p >= 0 {
                if m.thumb(p) == nil, let img = await AppModel.grab(pos: p, width: 384) { m.setThumb(p, img) }
            }
            let view = VStack(spacing: 8) {
                PreviewPane().frame(width: 1280, height: 720)
                ThumbStrip().frame(width: 1280, height: 84)
            }.environment(m).frame(width: 1280, height: 812).background(Color(white: 0.93))
            let r = ImageRenderer(content: view)
            r.scale = 1
            guard let cg = r.cgImage, let png = NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]) else { exit(1) }
            try? png.write(to: URL(fileURLWithPath: parts[2]))
            exit(0)
        }
    }
}
