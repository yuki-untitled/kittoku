# 配布 — Windows 版と Mac 版を、ffmpeg 同梱で配る

## Issue
なし

## 目的（Why）
ダウンロードして展開するだけで、初心者でもすぐに全機能を使えるようにする。ffmpeg を自分で探して置く手間をなくすため、配布パッケージに同梱する。初版は、Windows 版と Mac 版の両方が完成してから同時に公開する。

## 実現内容（What）

### 公開のしかた
- バージョン（`v0.1.0` など）のタグを付けると、自動で両 OS のパッケージを作り、GitHub の Releases に置く
- リリースノートは日本語と英語の両方で書く。版ごとのリリースノートが無いときは公開しない
- 各パッケージの SHA-256 チェックサムを、1 つのファイル（`kittoku-<バージョン>-SHA256SUMS.txt`）にまとめて一緒に公開する
- 公開する前に、自動テストと各 OS のビルド確認を通す。通らなければ公開しない

### Windows 版
- `kittoku-<バージョン>-windows-x64.zip` と `kittoku-<バージョン>-windows-arm64.zip`
- 中身: `kittoku.exe`、`LICENSE`、`THIRD_PARTY_LICENSES`、`README.md`、`README.en.md`。ファイルを 1 つにまとめ、利用者が迷わないようにするため、`kittoku.exe` に画面・CLI（[cli.md](cli.md)）・ffmpeg をすべて入れる
  - ダブルクリック（またはファイルを渡して起動）で画面を開き、`kittoku.exe cut …` のようにコマンドを付けて起動すると CLI として動く
  - CLI として使えるように、コンソールのアプリとして作る。Windows 11 24H2 以降では、エクスプローラーから起動してもコンソールの窓を作らないようにする（マニフェストの consoleAllocationPolicy）。それより前の Windows では、黒いコンソールの窓が一瞬だけ出て閉じる
  - ffmpeg は `kittoku.exe` の中に圧縮して入れ、初めて使うときに利用者のフォルダ（`%LOCALAPPDATA%\kittoku`）へ一度だけ取り出す。2 回目からは取り出したものを使う。kittoku の版を上げて ffmpeg が変わったときは取り出し直し、前のものは消す
- 展開してすぐ使える。インストールは不要
- 署名しないため、初回起動時に SmartScreen の警告が出る。README に「詳細情報 → 実行」で起動する手順を書く

### Mac 版
- `kittoku-<バージョン>-macos.dmg`。Apple Silicon と Intel の両方で動くユニバーサル版にする（Intel Mac の利用者も締め出さないため）
- 対応 OS は macOS 14 Sonoma 以降
- 中身: `kittoku.app` と、アプリケーションフォルダへのリンクだけ。ffmpeg、`kittoku-cli`（これもユニバーサル版）、`LICENSE`、`THIRD_PARTY_LICENSES`、`README.md`、`README.en.md` は、すべて `kittoku.app` の中に入れる（Windows 版と同じく、1 つにまとめるため）
- `kittoku-cli` は `kittoku.app/Contents/MacOS/kittoku-cli` にあり、同じ場所の ffmpeg を使う。README に、パスの通し方を書く
- dmg を開くと、Mac で定番の窓が出る: 左に `kittoku.app`、右にアプリケーションフォルダ、間に矢印があり、上に「kittoku を Applications フォルダへドラッグしてください」（日英）と書いてある。アイコンや文字が窓の端で切れない
- 署名・公証しないため、初回起動時に Gatekeeper の警告が出る。README に、起動を許可する手順（macOS 14 と macOS 15 以降のそれぞれ）を書く

### アプリアイコン
- 動画を切るソフトだと、ひと目で分かる絵にする: 開いたはさみが、フィルムの切れ目を挟んでいる
- 色は、オレンジからピンクの明るい暖色にする（利用者が複数の案から選んだ）
- Windows 版は、`kittoku.exe` のアイコン（エクスプローラー）と、ウィンドウのタイトルバー・タスクバーに出す。Mac 版は、Finder・Dock・dmg の窓に出す
- Mac 版は macOS のアイコンの決まり（角の丸い正方形の周りに余白と影）に合わせる。Windows 版は余白を付けずに大きく描く
- 16×16 の大きさでも、はさみとフィルムの形が分かる
- アイコンの絵はリポジトリの中で描き（フォントの字は使わない）、そこから各 OS の形式を作る

### ffmpeg の同梱
- 次の機能を含む ffmpeg を同梱する
  - デコード: MPEG-2、H.264、HEVC、AAC、MP2、AC-3
  - エンコード: MPEG-2、H.264、H.265（HEVC）、AV1、AAC（スマートカットと MP4 変換のため）
  - インターレース解除、24 コマに戻す処理（逆テレシネ）、縮小、無音検出、場面の切り替わり検出、画質の指標（VMAF）
  - ハードウェアエンコード: Windows は Media Foundation / Intel・NVIDIA・AMD の各方式、Mac は VideoToolbox
- Windows 版には、BtbN/FFmpeg-Builds の GPL 版（x64・arm64）を同梱する。上の機能をすべて含み、両方の CPU 向けがそろう定番のビルドのため
- Mac 版には、Martin Riedl さんのビルドサーバー（ffmpeg.martin-riedl.de）のリリース版の、Apple Silicon 用と Intel 用を同梱する。両方を 1 つのユニバーサル版にまとめるだけで、ほかの変更はしない。上の機能をすべて含み、ほかのライブラリに頼らずに単体で動き（macOS 12 以降）、ビルドした人の署名が付いているため
- Windows 版と Mac 版で、同じ版の FFmpeg を使う（初版は 9.1）。自動テストも、同じ版の ffmpeg で行う（OS の標準の ffmpeg は版が違い、スマートカットのオプションの違いで、配るものでは起きない失敗が出たため）
- 使うビルドは、取得先と SHA-256 をリポジトリに書いて固定する。パッケージを作るたびに取得して照合し、一致しなければパッケージを作らない
- BtbN の日付つきのビルドは、各月の最後のものだけが 2 年間残り、ほかは 14 日で消える。固定するのは、月の最後のビルドにする
- Martin Riedl さんのビルドは、Intel 用のリリース版を 2027 年 1 月で終える予定。それ以降に FFmpeg の版を上げるときは、Intel 用の入手先を選び直す
- x264・x265 を含み、GPL バージョン 3 の機能も有効にしたビルドのため、同梱する ffmpeg は GPL バージョン 3 になる。ffmpeg は kittoku とは別のプログラムとして同梱し、kittoku 本体は MIT ライセンスのままにする
- `THIRD_PARTY_LICENSES` に、同梱した ffmpeg のライセンス文、バージョン、ビルドの設定、ソースコードの入手先を記載する
- 同梱した版の FFmpeg のソース（ffmpeg.org が配る `ffmpeg-<版>.tar.xz`）を、公開のたびに Releases にも置く。上流のファイルが消えても、利用者がソースを入手できるようにするため。取得したソースは、ffmpeg.org の署名を確かめてから SHA-256 を固定し、公開のたびに照合する
- 字幕の読み取りと配置は libaribcaption（MIT ライセンス）の処理と表を Go に移して使っている（[captions.md](captions.md)）。`THIRD_PARTY_LICENSES` に、libaribcaption の著作権表示とライセンス文も記載する
- ffmpeg のバイナリはリポジトリに入れない（パッケージを作るときに取得する）

### 公開の条件
次をすべて満たしたときに初版を公開する。
- 初版に含めると決めたすべての仕様の受入基準を満たしている
- 自動テストがすべて通っている
- 実際の地デジ録画と AVCHD で、Windows と Mac の両方で、開く → 切る → 再生する、を手動で確認している

## 受入基準
1. **タグで公開**: `v0.1.0` のタグを push すると、Releases に Windows（x64・arm64）と Mac のパッケージ、同梱した版の FFmpeg のソース、チェックサムが置かれる
2. **Windows ですぐ使える**: ffmpeg を入れていない Windows 11 で zip を展開して `kittoku.exe` を起動すると、ファイルを開いてプレビューが表示される
3. **Mac ですぐ使える**: ffmpeg を入れていない Mac で dmg から `kittoku.app` をアプリケーションフォルダにコピーし、README の手順で起動すると、ファイルを開いてプレビューが表示される
4. **ライセンス**: パッケージ内の `THIRD_PARTY_LICENSES` に、同梱した ffmpeg のライセンス文とソースの入手先が書かれている
5. **リポジトリに入らない**: リポジトリの履歴に ffmpeg のバイナリが含まれていない
6. **チェックサム**: 公開されたチェックサムと、ダウンロードしたパッケージのチェックサムが一致する
7. **アイコン**: Windows のエクスプローラー・タスクバー、Mac の Finder・Dock に kittoku のアイコンが出る
8. **dmg の窓**: dmg を開くと、kittoku.app・アプリケーションフォルダ・矢印・案内の文が、どれも切れずに見える
9. **1 つのファイル**: Windows の zip を展開すると、実行するファイルは `kittoku.exe` だけで、ffmpeg を入れていない Windows でも、画面のプレビューと `kittoku.exe convert …`（CLI）の MP4 変換ができる

## 制約・関連機能
- Windows 版の対応 OS: Windows 10 / 11
- 署名・公証は初版では行わない。あとから対応できる

### 確認事項（未確定）
- パッケージのサイズの上限（ffmpeg の機能を絞るとサイズを減らせる）。初版は、圧縮した状態で Windows x64 版が約 71MB、arm64 版が約 51MB、Mac 版が約 77MB

## 変更理由
- なし: ffmpeg を同梱し、Windows 版と Mac 版を同時に初版として公開する方針を決めたため新規作成
- なし: MP4 変換の機能追加（24 コマに戻す処理・画質の指標）に合わせて、同梱する ffmpeg に含める機能を追加した
- なし: MP4 変換で AV1 を選べるようにしたため、同梱する ffmpeg のエンコーダに AV1 を加えた
- なし: 兄弟ツールの tottoku と名前をそろえるため、名称を TSKiri から kittoku（切っとく）に変えた
- なし: Windows 版の ffmpeg の入手先（BtbN の GPL 版）、Mac 版の対応 CPU（ユニバーサル版）と対応 OS（macOS 14 以降）を決めた
- なし: 字幕の読み取りに libaribcaption の文字の対応表を使うため、そのライセンス文を同梱することを追記した
- なし: 利用者の希望で、同梱した版の FFmpeg のソースを Releases にも置くことにした
- なし: 利用者の希望で、Windows 版は `kittoku.exe` 1 つに画面・CLI・ffmpeg をまとめ、Mac 版は `kittoku.app` の中に ffmpeg と CLI をまとめた
- なし: 初版の公開にあたり、BtbN のビルドを 11 月の最後のビルド（autobuild-2026-11-30-12-45。2 年間残る）に固定し直した
- なし: 利用者の希望で、アプリアイコン（はさみでフィルムを切る絵）と、Mac 版の dmg を開いたときの定番の窓を決めた
- なし: Mac 版の ffmpeg の入手先（Martin Riedl さんのビルド）と、使うビルドの固定のしかた、チェックサムのまとめ方、Mac 版の dmg の中身を決めた。同梱する ffmpeg が GPL バージョン 3 であることを明記した
