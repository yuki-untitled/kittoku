package sampletest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 仕様: docs/spec/sample-tests.md#受入基準

func TestMissingEnvDirIsError(t *testing.T) {
	// 受入基準 2: 存在しないフォルダを指定したら、それと分かるエラー
	t.Setenv(EnvVar, filepath.Join(t.TempDir(), "nosuch"))
	if _, err := Dir(); err == nil || !strings.Contains(err.Error(), EnvVar) {
		t.Errorf("エラーにならない、または内容が違う: %v", err)
	}
}

func TestFindWithDescriptions(t *testing.T) {
	// 受入基準 3 の土台: 説明ファイルのある録画だけを、サブフォルダも含めて見つける
	dir := t.TempDir()
	t.Setenv(EnvVar, dir)
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "a.m2ts"), "x")
	write(filepath.Join(dir, "a.json"), `{"種類":"地デジ録画","映像":"MPEG-2 1440x1080","パケット":"188バイト"}`)
	write(filepath.Join(dir, "clips", "b.ts"), "x")
	write(filepath.Join(dir, "clips", "b.json"), `{"種類":"AVCHD","映像":"H.264 1920x1080","パケット":"192バイト"}`)
	write(filepath.Join(dir, "nodesc.ts"), "x")               // 説明ファイルが無い
	write(filepath.Join(dir, "other.json"), `{"種類":"地デジ録画"}`) // 録画が無い
	d, err := Dir()
	if err != nil || d != dir {
		t.Fatalf("置き場所 %q %v", d, err)
	}
	s, err := Find(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || s[0].Name != "a.m2ts" || s[1].Name != "clips/b.ts" {
		t.Fatalf("見つけたサンプルが違う: %+v", s)
	}
	if s[0].Codec() != "MPEG-2" || s[0].PacketSize() != 188 || s[1].Codec() != "H.264" || s[1].PacketSize() != 192 {
		t.Errorf("説明の読み取りが違う: %+v", s)
	}
}

func TestEmptyDirSkips(t *testing.T) {
	// 受入基準 1 の土台: サンプルが無ければ skip（失敗ではない）
	t.Setenv(EnvVar, t.TempDir())
	ran := false
	t.Run("list", func(t *testing.T) {
		defer func() { ran = true }()
		List(t)
		t.Error("サンプルが無いのに skip されない")
	})
	if !ran {
		t.Error("サブテストが走らない")
	}
}
