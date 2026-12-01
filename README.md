# kittoku（切っとく）

日本語 | [English](README.en.md)

PC で、地デジ録画の TS や M2TS、ビデオカメラの AVCHD（.MTS / .M2TS）を、**再エンコードせずに（画質・音質を落とさずに）** カット編集するソフトです。

ほかのカットツールで「読み込めない」「切ったら再生できない」「古くて今の OS で動かない」といったことがあったので作りました。

- 字幕・データ放送・副音声も含め、すべてのストリームをそのまま残します
- カット位置は映像のキーフレームに吸着します（キーフレーム以外で切ると、次のキーフレームまで映像が出ないため）
- Windows 10/11（x64・ARM）と macOS 14 Sonoma 以降（Apple Silicon・Intel）で動きます
- 画面は日本語と英語に対応しています（Windows はメニューの「言語 / Language」、Mac は「設定」で切り替え）

## 兄弟ツール
| | 内容 |
|---|---|
| **kittoku**（このリポジトリ） | PC で、AVCHD・TS・M2TS を無劣化でカット編集するソフト |
| **[tottoku](https://github.com/yuki-untitled/tottoku)**（とっとく） | サーバーで録画したファイルを一元管理するライブラリ。カット編集もできます（開発予定） |

kittoku で切っとく、tottoku でとっとく。tottoku のカット編集には、kittoku のコア（`core/`）を使います。

## ダウンロード
[Releases](https://github.com/yuki-untitled/kittoku/releases) から、使う PC に合ったものをダウンロードしてください。ffmpeg も入っているので、ほかに入れるものはありません。

| PC | ファイル |
|---|---|
| Windows（ふつうの PC） | `kittoku-<版>-windows-x64.zip` |
| Windows（ARM の PC。Snapdragon など） | `kittoku-<版>-windows-arm64.zip` |
| Mac（Apple Silicon・Intel のどちらも） | `kittoku-<版>-macos.dmg` |

ダウンロードしたファイルが壊れていないかは、同じ場所にある `kittoku-<版>-SHA256SUMS.txt` の値と比べて確かめられます。

### Windows
1. zip を右クリックして「すべて展開」し、できたフォルダの `kittoku.exe` を起動します。インストールは要りません。`kittoku.exe` 1 つに ffmpeg とコマンドライン版も入っています（ffmpeg は、初めて使うときに `%LOCALAPPDATA%\kittoku` へ取り出します）。Windows 11 24H2 より前の Windows では、起動したときに黒い窓が一瞬出て消えます。コマンドラインでも使えるようにしているためで、問題はありません
2. 初めて起動すると「Windows によって PC が保護されました」と出ることがあります。署名をしていないためです。「詳細情報」を押し、「実行」を押すと起動します（次からは出ません）

### Mac
1. dmg を開き、出てきた窓で `kittoku.app` を「Applications」フォルダにドラッグします
2. 初めて起動すると「開けません」「開発元を確認できません」と出ます。署名と公証をしていないためです。次のどちらかで起動を許可してください（一度だけで済みます）
   - macOS 15 以降: 「完了」で閉じたあと、「システム設定」→「プライバシーとセキュリティ」を開き、下の方の「“kittoku”は開発元を確認できないため…」の横の「このまま開く」を押して、パスワードを入れます
   - macOS 14: Finder で `kittoku.app` を右クリック（または Control キーを押しながらクリック）して「開く」を選び、出てきた画面で「開く」を押します
3. コマンドライン版の `kittoku-cli` は、`kittoku.app` の中（`/Applications/kittoku.app/Contents/MacOS/kittoku-cli`）に入っています（下の「コマンドライン版」）

## 使い方
1. kittoku を起動し、ファイルをウィンドウにドラッグ&ドロップする（または「ファイルを開く」）
2. 切りたい位置まで移動する。タイムラインのクリック・ドラッグ、← / → キー、下の操作ボタンのほか、サムネイル一覧かタイムラインの上でマウスホイールを回す（トラックパッドなら横にスワイプする）と、キーフレームの間を移動できます
3. 再生ボタン（またはスペースキー）で、その位置から映像と音声を再生して確かめられます。止めた所が現在位置になります
4. 「開始に設定 (I)」「終了に設定 (O)」で範囲を決める。複数の区間を切り出すときは「区間を追加 (A)」（区間リストは動画の左にあります）
5. 「出力形式」を選び（元と同じ / TS .ts / M2TS .m2ts / MTS・AVCHD .mts / MP4）、「書き出し」を押す（区間ごとに別ファイル / 1ファイルに結合）

**MP4 に書き出す**: 「出力形式」で「MP4（変換・容量削減）」を選ぶと、H.264 / H.265 / AV1 で作り直して容量を減らせます（地デジのインターレースは自動で解除し、16:9 にします）。書き出す前に、目安の大きさと処理時間を表示します。H.264・H.265 の映像（AVCHD など）は、「MP4（入れ替え・無劣化）」で画質を落とさずに MP4 にできます。字幕は、オン・オフできる字幕として MP4 に入ります。データ放送は MP4 に入りません。

**スマートカット**（地デジの MPEG-2、AVCHD などの H.264）: 位置の表示の右の「スマートカット」をオンにすると、← / → で 1 フレームずつ動かし、フレーム単位で切れます（Windows は Ctrl + ← / →、Mac は ⌘ + ← / → でキーフレームへ）。切る位置の前後のわずかな部分だけを作り直し、残りは無劣化のままです。

**字幕**（地デジ・BS の録画）: 現在位置の字幕が、テレビと同じ見た目でプレビューに重なって表示されます（「表示」メニューで切り替え）。動画の右の字幕の欄では、字幕を一覧・検索でき、選ぶとその場面へ移ります。

CM のように「いらない部分」を選ぶほうが楽なときは、区間リストの上で「消す区間」に切り替えます。追加した区間を除いた残りが、1つのファイルにつながって書き出されます。

| キー | 動作 |
|---|---|
| ← / → | 前 / 次のキーフレーム |
| Shift + ← / → | 10 個前 / 後のキーフレーム |
| Home / End（Mac は fn + ← / →） | 先頭 / 末尾 |
| スペース | 再生 / 停止 |
| ↑ / ↓ | 前 / 次の字幕 |
| I / O | 開始 / 終了に設定 |
| A | 区間を追加 |
| Delete（Mac は delete） | 選んだ区間を消す |
| Ctrl+O / Ctrl+Shift+O（Mac は ⌘） | ファイルを開く / プロジェクトを開く |
| Ctrl+S / Ctrl+Shift+S（Mac は ⌘） | プロジェクトを保存 / 名前を付けて保存 |
| Ctrl+E（Mac は ⌘E） | 書き出し |
| Ctrl+F（Mac は ⌘F） | 字幕を検索（Esc で戻る） |

区間と設定は「ファイル」メニューから、プロジェクト（`.ktk`）として保存できます。あとでプロジェクトを開く（ウィンドウにドロップしてもよい）と、同じ元ファイル・区間・設定で作業を再開できます。中身は JSON なので、テキストエディタでも読めます。

## 対応形式
- 拡張子: .ts .mts .m2ts .m2t .trp .tp（中身を見て 188 バイトの TS と 192 バイトの M2TS/AVCHD を自動で判別）
- 映像: MPEG-2 / H.264 / HEVC
- スクランブル（暗号化）された映像は扱えません

## 出力形式の変換
- TS（188 バイト）と M2TS/MTS（192 バイト）を相互に変換できます。パケットを包み直すだけなので、映像・音声は劣化しません
- .m2ts と .mts は中身が同じ形式で、拡張子だけが違います

## 注意
- AVCHD の BDMV フォルダの中から切り出した場合、出力は単体の .MTS/.M2TS ファイルになります。プレイリスト（.MPL）などは更新しないので、カメラやレコーダーで再生するためのディスク構造にはなりません

## プレビューと ffmpeg
配布パッケージには ffmpeg を同梱していて（Windows は `kittoku.exe` の中、Mac は `kittoku.app` の中）、プレビュー・サムネイル・再生・スマートカット・MP4 への書き出しに使います。無劣化カットそのものには ffmpeg を使わないので、ffmpeg がなくてもカットと書き出しはできます。

## ソースからビルド
Go 1.24 以降が必要です。外部の Go ライブラリには依存していません。

```sh
# Windows 版（どの OS からでもクロスコンパイルできます）
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o kittoku.exe ./windows   # ffmpeg を内包するのは tools/package.sh

# Mac 版（macOS と Xcode が必要。mac/build/kittoku.app ができます）
mac/build.sh

# コマンドライン版（macOS・Linux 用）
go build -o kittoku-cli ./cmd/kittoku-cli

# 配布パッケージ（ffmpeg を取得して同梱します。dist/ にできます）
tools/package.sh 0.1.0 windows-amd64   # windows-arm64 / macos も同じ
```

## コマンドライン版（kittoku-cli）
画面を使わずに、まとめて・自動で切るためのコマンドです。Windows・macOS・Linux で動きます。

- **Windows**: `kittoku.exe` にコマンドを付けて使います（例: `kittoku.exe info 録画.ts`）。下の例の `kittoku-cli` を `kittoku.exe` に読み替えてください
- **Mac**: `/Applications/kittoku.app/Contents/MacOS/kittoku-cli` です。`ln -s /Applications/kittoku.app/Contents/MacOS/kittoku-cli /usr/local/bin/kittoku-cli` のようにリンクを作ると、`kittoku-cli` だけで使えます
- **Linux**: ソースからビルドしてください（ffmpeg は別に入れてください）

```sh
kittoku-cli info 録画.ts
kittoku-cli cut 録画.ts -o 本編.ts --remove --range 0:12:30-0:14:00 --range 0:27:00-0:28:30
kittoku-cli cut --project 録画.ktk -o 本編.ts
kittoku-cli cut 録画.ts -o 本編.ts --smart --remove --range 0:12:30.400-0:14:00.133 --join   # フレーム単位
kittoku-cli convert 録画.ts -o 録画.mp4 --codec h264 --quality standard   # MP4 に変換
kittoku-cli captions 録画.ts -o 録画.srt   # 字幕を SRT で書き出す
kittoku-cli --help
```

- `--range 開始-終了` は何回でも書けます。`--remove` を付けると「消す区間」になります
- `--json` で結果を JSON で出します。終了コードは 0（成功）・1（エラー）・2（指定の誤り）・130（Ctrl+C で中止）です

## 構成
| パス | 内容 |
|---|---|
| `core/` | TS の解析と無劣化カット（OS 共通）。下の package が使う TS の読み書きの部品も持つ |
| `core/captions/` | 字幕（ARIB STD-B24）の読み取りと配置、SRT |
| `core/smartcut/` | スマートカット（MPEG-2・H.264 のフレーム単位のカット） |
| `core/convert/` | MP4 への入れ替え・変換 |
| `core/project/` | プロジェクトファイル（.ktk） |
| `internal/editor/` | 編集の状態（Windows 版・Mac 版で共通） |
| `internal/testts/`・`internal/sampletest/` | テスト用の TS の合成と、実際の録画を使うテストの土台 |
| `i18n/` | 日本語と英語の文言（Windows 版・Mac 版で共通） |
| `windows/` | Windows 版（Win32 の画面。コマンドラインと ffmpeg も入る） |
| `mac/` | Mac 版 GUI（SwiftUI。`Sources/Kittoku/` の中は `App/`・`Model/`・`Views/` に分け、`mac/bridge/` が Go の core とのつなぎ） |
| `cmd/kittoku-cli/`・`internal/cli/` | コマンドライン版（Windows では `kittoku.exe` に入る） |
| `assets/icon/` | アプリアイコン（`icon.swift` で描き、`tools/mkicons.sh` で各 OS の形式にする） |
| `tools/` | 配布パッケージの作成（`package.sh`、Mac の dmg の窓は `dmg/`）、同梱する ffmpeg の取得（`fetch-ffmpeg.sh`・`ffmpeg.json`）、Windows 用のリソース（マニフェストとアイコン）の生成（`mksyso.py`） |
| `docs/spec/` | 仕様 |

## ライセンス
kittoku は [MIT](LICENSE) です。同梱する ffmpeg は GPL バージョン 3 で、kittoku とは別のプログラムとして入っています。ffmpeg のソースの入手先やビルドの設定、字幕の処理で使っている libaribcaption のライセンスは、[THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES) に書いてあります。
