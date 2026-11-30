package main

// プロジェクトファイルの保存・読み込み（Mac 版）。
// 読み込みは、loadProject（読む・元ファイルを探す）→ checkSource（照合）→ open（元ファイルを開く）
// → applyProject（区間と設定を戻す）の順に、画面が確かめながら進める。
// 仕様: docs/spec/project-file.md

import (
	"errors"
	"github.com/yuki-untitled/kittoku/core/project"

	"github.com/yuki-untitled/kittoku/i18n"
)

// saveProject は、いまの区間と出力の設定を path に保存する。
// 仕様: docs/spec/project-file.md#保存
func (b *bridge) saveProject(r request) (any, error) {
	if b.s == nil {
		return nil, errors.New(i18n.T("msg.nothing_to_save"))
	}
	p := b.s.Project()
	p.Output = project.ProjectOutput{Format: r.Format, Join: r.Join}
	if r.Format == "mp4" {
		p.Output.Codec, p.Output.Quality, p.Output.HD720 = r.Codec, r.Quality, r.HD720
	}
	if err := project.SaveProject(r.Path, b.s.Info.Path, p); err != nil {
		return nil, errors.New(i18n.T("msg.save_failed", err))
	}
	return map[string]any{}, nil
}

// loadProject は、プロジェクトを読み、元ファイルを探す（見つからなければ source は ""）。
// 新しい kittoku で保存された読めない形式なら、更新を促す文のエラーになる。
// 仕様: docs/spec/project-file.md#読み込み
func (b *bridge) loadProject(path string) (any, error) {
	p, err := project.LoadProject(path)
	if err != nil {
		return nil, err
	}
	b.proj = p
	src := p.FindSource(path)
	return map[string]any{"source": src, "missing": i18n.T("msg.source_missing", p.Source.AbsPath)}, nil
}

// checkSource は、元ファイルが保存したときと同じかを照合する（違えば warning に警告の文）。
func (b *bridge) checkSource(src string) (any, error) {
	if b.proj == nil {
		return nil, errors.New("no project")
	}
	ok, err := b.proj.SourceMatches(src)
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{"warning": i18n.T("msg.source_differs")}, nil
	}
	return map[string]any{}, nil
}

// applyProject は、開いた元ファイルに、プロジェクトの区間・モード・出力の設定を戻す。
// スマートカットのプロジェクトで、フレームの一覧をまだ読んでいなければ、読む仕事を始める
// （読み終わったら、画面がもう一度 applyProject を送る）。
func (b *bridge) applyProject() (any, error) {
	p, s := b.proj, b.s
	if p == nil || s == nil {
		return nil, errors.New("no project")
	}
	if p.Smart && s.Frames == nil && s.SmartReason(b.ffmpeg) == "" {
		return b.startFrames(), nil
	}
	s.ApplyProject(p)
	b.proj = nil
	o := p.Output
	return map[string]any{"state": b.state(), "output": map[string]any{
		"format": o.Format, "join": o.Join, "codec": o.Codec, "quality": o.Quality, "hd720": o.HD720}}, nil
}
