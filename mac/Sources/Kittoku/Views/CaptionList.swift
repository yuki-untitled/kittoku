import SwiftUI

/// 字幕の一覧: 検索欄と、開始時刻・本文。選ぶとその字幕の開始時刻へ移る。現在位置の字幕を強調する。
/// 仕様: docs/spec/captions.md#字幕の一覧から移動
struct CaptionList: View {
    @Environment(AppModel.self) private var m
    @FocusState private var searchFocused: Bool

    var body: some View {
        @Bindable var m = m
        VStack(alignment: .leading, spacing: 6) {
            Text(m.t("tab.captions")).font(.headline)
            TextField(m.t("captions.search"), text: $m.captionQuery).textFieldStyle(.roundedBorder)
                .focused($searchFocused)
                .onChange(of: m.focusSearchRequest) { _, _ in searchFocused = true }
            ScrollViewReader { proxy in
                List(m.captionItems) { c in
                    Text(c.text).lineLimit(1).monospacedDigit()
                        .fontWeight(c.id == m.captionIdx ? .bold : .regular)
                        .listRowBackground(c.id == m.captionIdx ? Color.accentColor.opacity(0.25) : Color.clear)
                        .contentShape(Rectangle())
                        .onTapGesture { m.goToCaption(c.id) }
                        .id(c.id)
                }
                .overlay {
                    if m.isOpen && m.captionsLoaded && m.captionItems.isEmpty && m.captionQuery.isEmpty {
                        Text(m.t("captions.none")).foregroundStyle(.secondary)
                    }
                }
                .onChange(of: m.captionIdx) { _, i in
                    if i >= 0 { withAnimation { proxy.scrollTo(i, anchor: .center) } }
                }
            }
            .border(Color.secondary.opacity(0.3))
        }
    }
}
