// 開発用: 環境変数 KITTOKU_SNAPSHOT="録画のパス|秒|出力.png" で起動すると、その時刻のプレビュー欄（字幕を含む）を
// PNG に書き出して終了する。画面を撮れない環境で、字幕の見た目を確かめるため（captions.md の受入基準 4-2 の確認の補助）。
import AppKit
import SwiftUI

@MainActor
enum Snapshot {
    /// 開発用: KITTOKU_PLAYCHECK="録画|開始の秒|再生する秒|出力.png" で、再生してから止め、
    /// そのときの絵（字幕を含む）を PNG に書き、再生の時計・止めた位置・経過時間を標準出力に書いて終了する（playback.md の確認の補助）。
    /// 開発用: KITTOKU_PROJCHECK="録画|保存先.ktk" で、区間を足して保存し、開き直した結果を出して終える。
    /// 仕様: docs/spec/project-file.md#受入基準
    static func projectCheckIfRequested(_ m: AppModel) {
        guard let spec = ProcessInfo.processInfo.environment["KITTOKU_PROJCHECK"] else { return }
        let parts = spec.components(separatedBy: "|")
        guard parts.count == 2 else { exit(2) }
        let title = { NSApp.windows.first { $0.identifier?.rawValue.contains("main") ?? false }?.title ?? "" }
        m.open(URL(fileURLWithPath: parts[0]))
        Task {
            while !m.isOpen || m.busy { try? await Task.sleep(for: .milliseconds(100)) }
            for (a, b) in [(10, 20), (40, 60), (100, 130)] {
                m.goTo(a); m.setIn(); m.goTo(b); m.setOut(); m.addSeg()
            }
            m.format = "mp4"
            m.codec = "hevc"
            print("after edit: dirty=\(m.dirty) title=\(title())")
            m.projPath = parts[1]
            m.saveProject(as: false)
            print("after save: dirty=\(m.dirty) title=\(title())")
            m.format = "same"
            m.codec = "h264"
            m.clearSegs()
            m.dirty = false
            m.openProject(URL(fileURLWithPath: parts[1]))
            try? await Task.sleep(for: .milliseconds(300))
            while m.busy || m.projPath == nil { try? await Task.sleep(for: .milliseconds(100)) }
            print("reopened: segs=\(m.segs.count) format=\(m.format) codec=\(m.codec) dirty=\(m.dirty) title=\(title())")
            exit(0)
        }
    }

    static func playCheckIfRequested(_ m: AppModel) {
        guard let spec = ProcessInfo.processInfo.environment["KITTOKU_PLAYCHECK"] else { return }
        let parts = spec.components(separatedBy: "|")
        guard parts.count == 4, let t0 = Double(parts[1]), let dur = Double(parts[2]) else { exit(2) }
        m.open(URL(fileURLWithPath: parts[0]))
        Task {
            while !m.isOpen || m.busy { try? await Task.sleep(for: .milliseconds(100)) }
            m.loadCaptions()
            while !m.captionsLoaded { try? await Task.sleep(for: .milliseconds(100)); m.send(["op": "state"]) }
            m.seek(t0)
            m.preview = await AppModel.grab(pos: m.cur, width: 960)
            let startT = m.curT
            let wall = Date()
            let strip0 = m.strip
            m.startPlayback()
            // 再生中の一覧の動き（0.1 秒ごとの、中央の位置 + ずらす量）。滑らかなら少しずつ増え続ける
            var slide: [String] = []
            var caps: [Int] = [] // 字幕の欄で強調している字幕の番号の移り変わり
            while Date().timeIntervalSince(wall) < dur {
                try? await Task.sleep(for: .milliseconds(100))
                if let c = m.strip.dropFirst(m.strip.count / 2).first {
                    slide.append(String(format: "%.2f", Double(c) + m.stripFrac))
                }
                if caps.last != m.captionIdx { caps.append(m.captionIdx) }
            }
            print("slide=" + slide.joined(separator: " "))
            print("captions=" + caps.map(String.init).joined(separator: " → "))
            let clock = m.playT
            // 再生中のサムネイル一覧（中央の位置と、取得済みの枚数）
            print("strip before=\(strip0) during=\(m.strip) loaded=\(m.strip.filter { $0 >= 0 && m.thumb($0) != nil }.count)/\(m.strip.filter { $0 >= 0 }.count)")
            let view = PreviewPane().environment(m).frame(width: 960, height: 540)
            let r = ImageRenderer(content: view)
            r.scale = 1
            if let cg = r.cgImage, let png = NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]) {
                try? png.write(to: URL(fileURLWithPath: parts[3]))
            }
            m.stopPlayback()
            print(String(format: "start=%.3f clock=%.3f advanced=%.3f wall=%.3f stoppedAt=%.3f playing=%@",
                         startT, clock, clock - startT, Date().timeIntervalSince(wall), m.curT, m.playing ? "yes" : "no"))
            try? await Task.sleep(for: .seconds(1)) // 止めたあとの片づけ（Player の解放）まで確かめる
            print("released")
            exit(0)
        }
    }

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
