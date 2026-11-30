# kittoku 仕様一覧

コードを書く・直す前に、関連する仕様を読むこと。仕様には Why と What を書き、How（実装の詳細）は書かない。

## 機能
| 仕様 | 内容 | 初版（v0.1.0） | 状態 |
|---|---|---|---|
| [ts-input.md](ts-input.md) | TS / M2TS / AVCHD の読み込み、形式の判別、エラー | 含む | 実装済み・自動テストあり |
| [cut-export.md](cut-export.md) | キーフレーム単位の無劣化カットと書き出し、形式の変換 | 含む | 実装済み・自動テストあり |
| [gui.md](gui.md) | 操作画面（Windows / Mac で同じ画面） | 含む | Windows・Mac で実装済み。編集の状態は両方とも internal/editor を使う（自動テストあり）。Mac は画面を確認済み、Windows は実機で未確認 |
| [i18n.md](i18n.md) | 日本語と英語の切り替え | 含む | Windows・Mac・CLI で実装済み・自動テストあり。リリースノートは日英で用意済み |
| [remove-mode.md](remove-mode.md) | 消す区間の指定 | 含む | Windows・Mac・CLI で実装済み・自動テストあり |
| [project-file.md](project-file.md) | 区間や設定の保存・読み込み | 含む | Windows・Mac・CLI で実装済み・自動テストあり（Mac は保存・開き直しを確認済み） |
| [cli.md](cli.md) | コマンドライン版 | 含む | 実装済み・自動テストあり（`detect-cm`・`convert` は各機能と一緒に追加） |
| [preview.md](preview.md) | プレビューとサムネイル一覧 | 含む | Windows・Mac で実装済み（縦横比・インターレース対策・フレーム単位のプレビューと、サムネイル一覧の並べ方は自動テストあり。Mac は画面を確認済み、Windows は実機で未確認） |
| [smart-cut.md](smart-cut.md) | 端だけ再エンコードして、フレーム単位で切る | 含む | MPEG-2 と H.264（IDR をキーフレームとするもの。AVCHD など）を core・CLI・Windows と Mac の画面で実装済み（MPEG-2 は受入基準 1〜7・9、H.264 は合成した AVCHD 風の映像で 1〜5・7 を自動テストで確認）。本物の AVCHD での確認（受入基準 11）と、受入基準 12（実機の確認）は未 |
| [convert.md](convert.md) | MP4 への入れ替え・変換 | 含む | 初版の範囲（入れ替え・かんたん設定）を core・CLI・Windows と Mac の画面で実装済み（Mac の橋渡しは自動テストあり）。詳細設定などは v0.2 以降 |
| [playback.md](playback.md) | 画面の中で、映像と音声を再生する | 含む | Mac・Windows で実装済み（取り出しの引数は自動テストあり。Mac は再生・停止・字幕を確認済み。音と映像のずれは耳で確認待ち。Windows は実機で未確認） |
| [captions.md](captions.md) | 字幕の読み取り・プレビューへの表示・一覧から移動・MP4 への字幕トラック | 含む | core・CLI・Windows・Mac で実装済み（読み取り・終わりの時刻・配置・外字の絵・検索・MP4 の字幕トラックは自動テストあり。テレビと同じ見た目は Mac で描いた画像を確認済み、Windows は実機で未確認。受入基準 1 は「字幕の例」待ち） |
| [cm-detect.md](cm-detect.md) | CM の自動検出（手がかり選択式） | 未定 | 未実装 |
| [release.md](release.md) | 配布（Windows / Mac、ffmpeg 同梱） | 含む | パッケージの作成（tools/package.sh）と、タグでの公開（release.yml）を実装済み。パッケージの中身・アイコン・dmg の窓は Mac で確認済み。実際の公開と、各 OS での起動の確認は未 |
| [sample-tests.md](sample-tests.md) | 実際の録画を使うテスト（録画はリポジトリに入れない） | 含む | 実装済み（読み込み・切り出し・プレビューのテスト） |

## バグ
| 仕様 | 内容 | 状態 |
|---|---|---|
| [bugs/000_preview-aspect-ratio.md](bugs/000_preview-aspect-ratio.md) | 地デジ・AVCHD のプレビューが 4:3 で表示される | 修正済み・自動テストあり（ffmpeg がある環境のみ） |
| [bugs/001_partial-audio-at-cut-start.md](bugs/001_partial-audio-at-cut-start.md) | 切り出したファイルの先頭に、半端な音声データが入る | 修正済み（地デジ AAC のフレームのずれは実害なしとして残す） |
