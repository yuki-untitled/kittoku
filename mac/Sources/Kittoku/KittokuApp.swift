// Mac 版の入口: ウィンドウ、メニュー、キー操作、言語の設定。
// 仕様: docs/spec/gui.md
// 仕様: docs/spec/i18n.md#切り替え
import AppKit
import SwiftUI

@main
struct KittokuApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model = AppModel()

    var body: some Scene {
        Window("kittoku", id: "main") {
            ContentView()
                .environment(model)
                .onAppear {
                    delegate.model = model
                    KeyHandler.install(model)
                    delegate.openPending()
                    Snapshot.runIfRequested(model)
                    Snapshot.playCheckIfRequested(model)
                }
        }
        .commands {
            CommandGroup(replacing: .newItem) {
                Button(model.t("menu.open").components(separatedBy: "\t")[0]) { model.chooseFile() }
                    .keyboardShortcut("o")
            }
            CommandGroup(after: .sidebar) {
                Button(model.t("menu.player")) { model.openExternalPlayer() }.disabled(!model.isOpen)
                Divider()
                Toggle(model.t("menu.captions").replacingOccurrences(of: "(&C)", with: "").replacingOccurrences(of: "&", with: ""),
                       isOn: Binding(get: { model.showCaptions }, set: { _ in model.toggleCaptions() }))
                Toggle(model.t("menu.thumbs").replacingOccurrences(of: "(&T)", with: "").replacingOccurrences(of: "&", with: ""),
                       isOn: Binding(get: { model.showThumbs }, set: { _ in model.toggleThumbs() }))
            }
        }
        Settings {
            SettingsView().environment(model)
        }
    }
}

/// 環境設定: 言語。仕様: docs/spec/i18n.md#切り替え
struct SettingsView: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        Form {
            Picker("言語 / Language", selection: Binding(get: { m.lang }, set: { m.setLanguage($0) })) {
                Text("日本語").tag("ja")
                Text("English").tag("en")
            }
            .pickerStyle(.radioGroup)
        }
        .padding(20)
        .frame(width: 320)
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    var model: AppModel?
    private var pending: [URL] = []

    /// Finder の「このアプリで開く」やアイコンへのドロップ。仕様: docs/spec/gui.md#ファイルを開く
    func application(_ application: NSApplication, open urls: [URL]) {
        pending = urls
        openPending()
    }

    @MainActor
    func openPending() {
        guard let m = model, let u = pending.first else { return }
        pending = []
        m.open(u)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    /// 書き出し中に終了するときは、中止して途中のファイルを消してから終える。仕様: docs/spec/gui.md#ウィンドウを閉じる
    @MainActor
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        model?.cancelAndWait()
        return .terminateNow
    }
}

/// キー操作。macOS の慣習に合わせ、先頭 / 末尾は Home / End（fn + ← / →）、
/// スマートカットのキーフレームへの移動は ⌘ + ← / → にする。
/// 仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
/// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
@MainActor
enum KeyHandler {
    private static var monitor: Any?

    private static var wheel: Any?

    static func install(_ m: AppModel) {
        guard monitor == nil else { return }
        // マウスホイールで 1 つずつ動く（区間リストなど、スクロールする欄の上ではその欄をスクロールする）
        wheel = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { e in
            guard m.isOpen, let v = e.window?.contentView?.hitTest(e.locationInWindow), v.enclosingScrollView == nil else { return e }
            let d = e.scrollingDeltaY
            if abs(d) < 0.5 || e.momentumPhase != [] { return nil }
            m.step(d > 0 ? -1 : 1)
            return nil
        }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { e in
            // 文字を入力している欄（保存ダイアログなど）には渡す
            if let r = e.window?.firstResponder, r is NSTextView { return e }
            guard e.window?.identifier?.rawValue.contains("main") ?? true, m.isOpen else { return e }
            let f = e.modifierFlags.intersection(.deviceIndependentFlagsMask)
            let shift = f.contains(.shift), cmd = f.contains(.command)
            switch e.keyCode {
            case 123: // ←
                if cmd { m.jumpKey(-1) } else { m.step(shift ? -10 : -1) }
                return nil
            case 124: // →
                if cmd { m.jumpKey(1) } else { m.step(shift ? 10 : 1) }
                return nil
            case 49: // スペース: 再生 / 停止。仕様: docs/spec/playback.md#再生と停止
                if cmd { return e }
                m.togglePlay()
                return nil
            case 115: // Home
                m.goTo(0)
                return nil
            case 119: // End
                m.goTo(m.end)
                return nil
            default:
                break
            }
            if cmd || f.contains(.control) || f.contains(.option) { return e }
            switch e.charactersIgnoringModifiers?.lowercased() {
            case "i": m.setIn()
            case "o": m.setOut()
            case "a": m.addSeg()
            default: return e
            }
            return nil
        }
    }
}
