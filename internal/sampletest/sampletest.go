// Package sampletest は、リポジトリに入れない実際の録画（サンプル）をテストから使うための道具。
// サンプルは samples/（git の管理外）か、環境変数 KITTOKU_SAMPLES のフォルダに置き、
// 隣に同じ名前の説明ファイル（JSON）を置く。
// 仕様: docs/spec/sample-tests.md
package sampletest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// EnvVar は、サンプルの置き場所を指定する環境変数。
const EnvVar = "KITTOKU_SAMPLES"

// Desc はサンプルの説明ファイル。番組名などは書かなくてよい。
// 仕様: docs/spec/sample-tests.md#サンプルの説明ファイル
type Desc struct {
	Kind   string   `json:"種類"` // 地デジ録画 / AVCHD など
	Video  string   `json:"映像"` // MPEG-2 1440x1080 1080i … など
	Packet string   `json:"パケット"`
	Device string   `json:"機器,omitempty"`
	Checks []string `json:"確かめたいこと,omitempty"`
	// CM の境目の正解（フレーム番号）。CM 検出の精度の確認に使う。仕様: docs/spec/cm-detect.md
	CMFrames []int `json:"CMの境目_フレーム,omitempty"`
	// 字幕の正解（利用者が目で確かめたもの）。仕様: docs/spec/captions.md#受入基準
	Captions []CaptionExample `json:"字幕の例,omitempty"`
}

// CaptionExample は、字幕の正解の 1 件（開始の秒と本文。改行は「\n」）。
type CaptionExample struct {
	Sec  float64 `json:"秒"`
	Text string  `json:"本文"`
}

// Sample は録画 1 本と、その説明。
type Sample struct {
	Path string // 録画のパス
	Name string // 表示用の名前（置き場所からの相対パス）。テストの出力にはこれだけを使う
	Desc Desc
}

// Codec は説明の「映像」から、kittoku のコーデック名（MPEG-2 / H.264 / HEVC）を取り出す。分からなければ ""。
func (s Sample) Codec() string {
	for _, c := range []string{"MPEG-2", "H.264", "HEVC"} {
		if strings.Contains(s.Desc.Video, c) {
			return c
		}
	}
	return ""
}

// PacketSize は説明の「パケット」から 188 / 192 を取り出す。分からなければ 0。
func (s Sample) PacketSize() int {
	switch {
	case strings.Contains(s.Desc.Packet, "188"):
		return 188
	case strings.Contains(s.Desc.Packet, "192"):
		return 192
	}
	return 0
}

var videoExts = []string{".ts", ".m2ts", ".mts", ".m2t", ".trp", ".tp"}

// Dir はサンプルの置き場所を返す。KITTOKU_SAMPLES が設定されていればそれ、無ければリポジトリ直下の samples/。
// KITTOKU_SAMPLES が存在しないフォルダを指していれば、設定ミスとしてエラーを返す。
// samples/ が無いときは "" を返す。
func Dir() (string, error) {
	if d := os.Getenv(EnvVar); d != "" {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return "", fmt.Errorf("%s=%q のフォルダがありません。設定を確かめてください", EnvVar, d)
		}
		return d, nil
	}
	root, err := repoRoot()
	if err != nil {
		return "", nil
	}
	d := filepath.Join(root, "samples")
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		return "", nil
	}
	return d, nil
}

func repoRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", errors.New("go.mod が見つかりません")
		}
		d = parent
	}
}

// Find は置き場所の中（サブフォルダも含む）から、説明ファイルのある録画をすべて探す。
func Find(dir string) ([]Sample, error) {
	var out []Sample
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(p), ".json") {
			return err
		}
		stem := strings.TrimSuffix(p, filepath.Ext(p))
		video := ""
		for _, e := range videoExts {
			if st, err := os.Stat(stem + e); err == nil && !st.IsDir() {
				video = stem + e
				break
			}
		}
		if video == "" {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var desc Desc
		if err := json.Unmarshal(data, &desc); err != nil {
			rel, _ := filepath.Rel(dir, p)
			return fmt.Errorf("説明ファイル %s を読めません: %v", rel, err)
		}
		rel, _ := filepath.Rel(dir, video)
		out = append(out, Sample{Path: video, Name: filepath.ToSlash(rel), Desc: desc})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// List はテストで使うサンプルを返す。サンプルが無ければ skip し、置き場所の設定ミスなら失敗させる。
// 仕様: docs/spec/sample-tests.md#テストの動き
func List(t testing.TB) []Sample {
	t.Helper()
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if dir == "" {
		t.Skipf("実際の録画のサンプルが無いため skip（samples/ に置くか、%s を設定する）", EnvVar)
	}
	s, err := Find(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) == 0 {
		t.Skip("サンプルの置き場所に、説明ファイルのある録画が無いため skip")
	}
	return s
}

// Filter は、cond を満たすサンプルだけを返す。1 本も無ければ skip する。
func Filter(t testing.TB, all []Sample, what string, cond func(Sample) bool) []Sample {
	t.Helper()
	var out []Sample
	for _, s := range all {
		if cond(s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		t.Skipf("%s のサンプルが無いため skip", what)
	}
	return out
}
