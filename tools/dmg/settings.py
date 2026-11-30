# dmgbuild の設定: 開くと、左に kittoku.app、右に Applications フォルダ、間に矢印の背景が出る定番の窓。
# kittoku-cli・README・ライセンスは、下の段の Extras フォルダに入れる。
# 使い方は tools/package.sh を参照（-D app=… -D extras=… -D background=… を渡す）。
# 仕様: docs/spec/release.md#mac-版
import os.path

app = defines["app"]  # noqa: F821（dmgbuild が渡す）
extras = defines["extras"]  # noqa: F821
appname = os.path.basename(app)

format = "UDZO"
filesystem = "HFS+"
files = [app, extras]
symlinks = {"Applications": "/Applications"}
hide_extension = [appname]

background = defines["background"]  # noqa: F821（1 倍と 2 倍をまとめた TIFF）
window_rect = ((200, 120), (660, 512))  # 中身 660×480 ＋ タイトルバー
default_view = "icon-view"
show_status_bar = False
show_tab_view = False
show_toolbar = False
show_pathbar = False
show_sidebar = False
icon_size = 112
text_size = 13
icon_locations = {
    appname: (165, 180),
    "Applications": (495, 180),
    os.path.basename(extras): (330, 375),
}
