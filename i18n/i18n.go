// Package i18n は、画面・メッセージ・エラーの文言を日本語と英語で引く。
// 文言は ja.json と en.json にあり、Windows 版・Mac 版・CLI で共通に使う。
// 文中の {0} {1} … は、T に渡した引数で置き換える。
// 仕様: docs/spec/i18n.md
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

//go:embed ja.json en.json
var files embed.FS

// Langs は対応している言語。先頭が基本の言語（文言が見つからないときに使う）。
var Langs = []string{"ja", "en"}

var (
	mu  sync.RWMutex
	cur = "ja"
	cat = map[string]map[string]string{}
)

func init() {
	for _, l := range Langs {
		d, err := files.ReadFile(l + ".json")
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(d, &m); err != nil {
			panic(fmt.Sprintf("i18n/%s.json: %v", l, err))
		}
		cat[l] = m
	}
}

// Catalog は言語 l の文言の一覧を返す（テストや、Mac 版へ渡すため）。
func Catalog(l string) map[string]string { return cat[l] }

// SetLang は表示する言語を切り替える。対応していない言語なら何もせず false を返す。
func SetLang(l string) bool {
	if _, ok := cat[l]; !ok {
		return false
	}
	mu.Lock()
	cur = l
	mu.Unlock()
	return true
}

// Lang はいま表示している言語を返す。
func Lang() string {
	mu.RLock()
	defer mu.RUnlock()
	return cur
}

// T は、いまの言語で key の文言を返す。見つからなければ基本の言語、それも無ければ key をそのまま返す。
func T(key string, args ...any) string {
	s, ok := cat[Lang()][key]
	if !ok {
		if s, ok = cat[Langs[0]][key]; !ok {
			s = key
		}
	}
	if len(args) == 0 {
		return s
	}
	pairs := make([]string, 0, len(args)*2)
	for i, a := range args {
		pairs = append(pairs, "{"+strconv.Itoa(i)+"}", fmt.Sprint(a))
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// Error は、表示するときの言語で文になるエラー。言語を切り替えたあとに表示しても訳される。
type Error struct {
	Key  string
	Args []any
	Err  error // 包んでいる元のエラー（文の最後の {n} に入る）
}

func (e *Error) Error() string {
	if e.Err != nil {
		return T(e.Key, append(append([]any{}, e.Args...), e.Err)...)
	}
	return T(e.Key, e.Args...)
}

func (e *Error) Unwrap() error { return e.Err }

// Err は key の文言のエラーを作る。
func Err(key string, args ...any) error { return &Error{Key: key, Args: args} }

// Wrap は err を包んだ、key の文言のエラーを作る。err は args のあとの {n} に入る。
func Wrap(err error, key string, args ...any) error { return &Error{Key: key, Args: args, Err: err} }
