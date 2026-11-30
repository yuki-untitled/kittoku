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
                    CloseGuard.install(model)
                    delegate.openPending()
                    Snapshot.runIfRequested(model)
                    Snapshot.playCheckIfRequested(model)
                    Snapshot.projectCheckIfRequested(model)
                }
        }
        .commands {
            CommandGroup(replacing: .newItem) {
                Button(menuLabel("menu.open")) { model.chooseFile() }
                    .keyboardShortcut("o")
                Button(menuLabel("menu.open_project")) { model.chooseProject() }
                    .keyboardShortcut("o", modifiers: [.command, .shift])
            }
            // プロジェクトの保存。仕様: docs/spec/project-file.md#保存
            CommandGroup(replacing: .saveItem) {
                Button(menuLabel("menu.save")) { model.saveProject(as: false) }
                    .keyboardShortcut("s").disabled(!model.isOpen || model.busy)
                Button(menuLabel("menu.save_as")) { model.saveProject(as: true) }
                    .keyboardShortcut("s", modifiers: [.command, .shift]).disabled(!model.isOpen || model.busy)
                Divider()
                Button(menuLabel("menu.export")) { model.export() }
                    .keyboardShortcut("e").disabled(!model.isOpen || model.busy)
            }
            CommandGroup(after: .sidebar) {
                Button(model.t("menu.player")) { model.openExternalPlayer() }.disabled(!model.isOpen)
                Divider()
                Toggle(model.t("menu.captions").replacingOccurrences(of: "(&C)", with: "").replacingOccurrences(of: "&", with: ""),
                       isOn: Binding(get: { model.showCaptions }, set: { _ in model.toggleCaptions() }))
                Button(menuLabel("menu.find_caption")) { model.focusCaptionSearch() }
                    .keyboardShortcut("f").disabled(!model.isOpen)
                Toggle(model.t("menu.thumbs").replacingOccurrences(of: "(&T)", with: "").replacingOccurrences(of: "&", with: ""),
                       isOn: Binding(get: { model.showThumbs }, set: { _ in model.toggleThumbs() }))
            }
        }
        Settings {
            SettingsView().environment(model)
        }
    }

    /// メニューの文言から、Windows 用のキーの書き添え（\tCtrl+S）とアクセスキー（&）を除く。
    private func menuLabel(_ key: String) -> String {
        model.t(key).components(separatedBy: "\t")[0].replacingOccurrences(of: "&", with: "")
    }
}

/// ウィンドウを閉じる前に、未保存の変更を確かめる（閉じるボタン・⌘W）。
/// SwiftUI のウィンドウの delegate を包み、windowShouldClose だけを受け持って、ほかは元の delegate に渡す。
/// 仕様: docs/spec/project-file.md#未保存の変更
@MainActor
final class CloseGuard: NSObject, NSWindowDelegate {
    private static var guards: [CloseGuard] = []
    private weak var inner: NSWindowDelegate?
    private weak var model: AppModel?

    static func install(_ m: AppModel) {
        DispatchQueue.main.async { // ウィンドウができてから
            for w in NSApp.windows where w.identifier?.rawValue.contains("main") ?? false && !(w.delegate is CloseGuard) {
                let g = CloseGuard()
                g.inner = w.delegate
                g.model = m
                w.delegate = g
                guards.append(g)
            }
        }
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        guard model?.confirmDiscard() ?? true else { return false }
        return inner?.windowShouldClose?(sender) ?? true
    }

    override func responds(to sel: Selector!) -> Bool {
        super.responds(to: sel) || (inner?.responds(to: sel) ?? false)
    }

    override func forwardingTarget(for sel: Selector!) -> Any? {
        inner?.responds(to: sel) ?? false ? inner : super.forwardingTarget(for: sel)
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
        m.openAny(u)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    /// 未保存の変更があれば保存するかを尋ねる（仕様: docs/spec/project-file.md#未保存の変更）。
    /// 書き出し中に終了するときは、中止して途中のファイルを消してから終える。仕様: docs/spec/gui.md#ウィンドウを閉じる
    @MainActor
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard model?.confirmDiscard() ?? true else { return .terminateCancel }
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

    static func install(_ m: AppModel) {
        guard monitor == nil else { return }
        // ホイール・横スワイプは、サムネイル一覧とタイムラインの上だけで受ける（AppModel.installScrollMonitor）
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { e in
            // 文字を入力している欄（字幕の検索欄・保存ダイアログなど）には渡す。Esc で検索欄から抜ける
            if let r = e.window?.firstResponder, r is NSTextView {
                if e.keyCode == 53, e.window?.identifier?.rawValue.contains("main") ?? false {
                    e.window?.makeFirstResponder(nil)
                    return nil
                }
                return e
            }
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
            case 126: // ↑: 前の字幕へ。仕様: docs/spec/captions.md#字幕の一覧から移動
                if cmd { return e }
                m.stepCaption(-1)
                return nil
            case 125: // ↓: 次の字幕へ
                if cmd { return e }
                m.stepCaption(1)
                return nil
            case 51, 117: // delete / 前方削除: 区間リストで選んでいる区間を消す
                if cmd { return e }
                m.delSeg()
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
