import SwiftUI

/// 現在位置の静止画。プレーヤーで再生したときと同じ縦横比で出す（Go 側で縦横比を直してある）。
/// 仕様: docs/spec/preview.md#現在位置のプレビュー
struct PreviewPane: View {
    @Environment(AppModel.self) private var m

    var body: some View {
        ZStack {
            Color(white: 0.07)
            if let img = m.preview {
                Image(decorative: img, scale: 1).resizable().aspectRatio(contentMode: .fit)
            } else {
                Text(message).foregroundStyle(Color(white: 0.67)).multilineTextAlignment(.center).padding()
            }
            // 現在位置の字幕を、テレビと同じ見た目で重ねる。仕様: docs/spec/captions.md#プレビューに重ねる
            if m.showCaptions, let sc = m.screen {
                CaptionOverlay(screen: sc, imageSize: m.preview.map { CGSize(width: $0.width, height: $0.height) })
            }
        }
    }

    private var message: String {
        guard m.path != nil else { return m.t("preview.drop") }
        return m.ffmpeg.isEmpty ? m.t("preview.no_ffmpeg") : m.t("preview.loading")
    }
}
