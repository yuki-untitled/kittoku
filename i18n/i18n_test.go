package i18n

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// 仕様: docs/spec/i18n.md#受入基準

var placeholder = regexp.MustCompile(`\{\d+\}`)

func placeholders(s string) []string {
	p := placeholder.FindAllString(s, -1)
	sort.Strings(p)
	return p
}

// 受入基準 6: 日本語にある文言はすべて英語にもあり、その逆も成り立つ。差し込む値の {n} もそろっている
func TestCatalogsMatch(t *testing.T) {
	ja, en := Catalog("ja"), Catalog("en")
	for k, v := range ja {
		e, ok := en[k]
		if !ok {
			t.Errorf("英語に無い: %s", k)
			continue
		}
		if strings.Join(placeholders(v), ",") != strings.Join(placeholders(e), ",") {
			t.Errorf("%s: 差し込む値が違う（ja %v / en %v）", k, placeholders(v), placeholders(e))
		}
		if strings.TrimSpace(e) == "" {
			t.Errorf("%s: 英語が空", k)
		}
	}
	for k := range en {
		if _, ok := ja[k]; !ok {
			t.Errorf("日本語に無い: %s", k)
		}
	}
}

// ソースで使っている鍵がすべて文言の一覧にあり、使っていない鍵が一覧に残っていないこと。
// 鍵は、文言の一覧の鍵と同じ頭（"err." "cli." など）を持つ文字列として探す。
func TestKeysUsed(t *testing.T) {
	ja := Catalog("ja")
	used := map[string]bool{}
	prefixes := map[string]bool{}
	for k := range ja {
		prefixes[regexp.QuoteMeta(strings.SplitN(k, ".", 2)[0])] = true
	}
	var alt []string
	for p := range prefixes {
		alt = append(alt, p)
	}
	key := regexp.MustCompile(`"((?:` + strings.Join(alt, "|") + `)(?:\.[a-z0-9_]+)+)"`)
	files, _ := filepath.Glob("../core/*.go")
	for _, g := range []string{"../core/*/*.go", "../cmd/*/*.go", "../windows/*.go", "../internal/*/*.go", "../mac/bridge/*.go", "../mac/Sources/Kittoku/*.swift", "../mac/Sources/Kittoku/*/*.swift"} {
		more, _ := filepath.Glob(g)
		files = append(files, more...)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		d, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range key.FindAllStringSubmatch(string(d), -1) {
			used[m[1]] = true
			if _, ok := ja[m[1]]; !ok {
				t.Errorf("%s: 文言の一覧に無い鍵 %q", filepath.Base(f), m[1])
			}
		}
	}
	for k := range ja {
		if !used[k] {
			t.Errorf("使われていない鍵: %s", k)
		}
	}
}

// 受入基準 5 の土台: エラーは表示するときの言語で文になる（切り替えたあとに表示しても訳される）
func TestErrorFollowsLanguage(t *testing.T) {
	defer SetLang(Lang())
	inner := Err("err.not_ts")
	err := Wrap(inner, "err.project_read")
	SetLang("ja")
	if !strings.Contains(err.Error(), "MPEG-TSとして認識できません") {
		t.Errorf("日本語にならない: %s", err)
	}
	SetLang("en")
	if got := err.Error(); got != "Cannot read the project file: Not recognized as MPEG-TS (sync byte 0x47 not found)" {
		t.Errorf("英語にならない: %s", got)
	}
	if !errors.Is(err, inner) {
		t.Errorf("包んだ元のエラーを辿れない")
	}
}

func TestFallback(t *testing.T) {
	defer SetLang(Lang())
	if SetLang("fr") {
		t.Errorf("対応していない言語に切り替わった")
	}
	SetLang("en")
	if got := T("no.such_key"); got != "no.such_key" {
		t.Errorf("無い鍵は鍵のまま返す: %q", got)
	}
	if got := T("status.exporting", 1, 3, "a.ts"); got != "Exporting (1/3): a.ts" {
		t.Errorf("差し込みが違う: %q", got)
	}
}
