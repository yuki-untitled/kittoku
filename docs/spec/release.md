# 配布 — Windows 版と Mac 版を、ffmpeg 同梱で配る

## Issue
なし

## 目的（Why）
ダウンロードして展開するだけで、初心者でもすぐに全機能を使えるようにする。ffmpeg を自分で探して置く手間をなくすため、配布パッケージに同梱する。初版は、Windows 版と Mac 版の両方が完成してから同時に公開する。

## 実現内容（What）

### 公開のしかた
- バージョン（`v0.1.0` など）のタグを付けると、自動で両 OS のパッケージを作り、GitHub の Releases に置く
- リリースノートは日本語と英語の両方で書く
- 各パッケージの SHA-256 チェックサムを一緒に公開する

### Windows 版
- `kittoku-<バージョン>-windows-x64.zip` と `kittoku-<バージョン>-windows-arm64.zip`
- 中身: `kittoku.exe`（GUI）、`kittoku-cli.exe`（[cli.md](cli.md)）、ffmpeg、`LICENSE`、`THIRD_PARTY_LICENSES`、`README.md`、`README.en.md`
- 展開してすぐ使える。インストールは不要
- 署名しないため、初回起動時に SmartScreen の警告が出る。README に「詳細情報 → 実行」で起動する手順を書く

### Mac 版
- `kittoku-<バージョン>-macos.dmg`
- 中身: ffmpeg を中に入れた `kittoku.app`、`kittoku-cli`
- 署名・公証しないため、初回起動時に Gatekeeper の警告が出る。README に、起動を許可する手順を書く

### ffmpeg の同梱
- 次の機能を含む ffmpeg を同梱する
  - デコード: MPEG-2、H.264、HEVC、AAC、MP2、AC-3
  - エンコード: MPEG-2、H.264、H.265（HEVC）、AV1、AAC（スマートカットと MP4 変換のため）
  - インターレース解除、24 コマに戻す処理（逆テレシネ）、縮小、無音検出、場面の切り替わり検出、画質の指標（VMAF）
  - ハードウェアエンコード: Windows は Media Foundation / Intel・NVIDIA・AMD の各方式、Mac は VideoToolbox
- ffmpeg は kittoku とは別のプログラムとして同梱し、kittoku 本体は MIT ライセンスのままにする
- `THIRD_PARTY_LICENSES` に、同梱した ffmpeg のライセンス文、バージョン、ビルドの設定、ソースコードの入手先を記載する
- ffmpeg のバイナリはリポジトリに入れない（パッケージを作るときに取得する）

### 公開の条件
次をすべて満たしたときに初版を公開する。
- 初版に含めると決めたすべての仕様の受入基準を満たしている
- 自動テストがすべて通っている
- 実際の地デジ録画と AVCHD で、Windows と Mac の両方で、開く → 切る → 再生する、を手動で確認している

## 受入基準
1. **タグで公開**: `v0.1.0` のタグを push すると、Releases に Windows（x64・arm64）と Mac のパッケージ、チェックサムが置かれる
2. **Windows ですぐ使える**: ffmpeg を入れていない Windows 11 で zip を展開して `kittoku.exe` を起動すると、ファイルを開いてプレビューが表示される
3. **Mac ですぐ使える**: ffmpeg を入れていない Mac で dmg から `kittoku.app` をアプリケーションフォルダにコピーし、README の手順で起動すると、ファイルを開いてプレビューが表示される
4. **ライセンス**: パッケージ内の `THIRD_PARTY_LICENSES` に、同梱した ffmpeg のライセンス文とソースの入手先が書かれている
5. **リポジトリに入らない**: リポジトリの履歴に ffmpeg のバイナリが含まれていない
6. **チェックサム**: 公開されたチェックサムと、ダウンロードしたパッケージのチェックサムが一致する

## 制約・関連機能
- Windows 版の対応 OS: Windows 10 / 11
- 署名・公証は初版では行わない。あとから対応できる

### 確認事項（未確定）
- Mac 版を Apple Silicon 専用にするか、Intel Mac も含めたユニバーサル版にするか
- Mac 版が対応する macOS の最低バージョン
- パッケージのサイズの上限（ffmpeg の機能を絞るとサイズを減らせる）

## 変更理由
- なし: ffmpeg を同梱し、Windows 版と Mac 版を同時に初版として公開する方針を決めたため新規作成
- なし: MP4 変換の機能追加（24 コマに戻す処理・画質の指標）に合わせて、同梱する ffmpeg に含める機能を追加した
- なし: MP4 変換で AV1 を選べるようにしたため、同梱する ffmpeg のエンコーダに AV1 を加えた
- なし: 兄弟ツールの tottoku と名前をそろえるため、名称を TSKiri から kittoku（切っとく）に変えた
