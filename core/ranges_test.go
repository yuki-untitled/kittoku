package core

import (
	"reflect"
	"testing"
)

// 仕様: docs/spec/remove-mode.md#受入基準
// 10 分の録画を秒単位の位置で表す（0〜600）。

func TestComplementJoin(t *testing.T) {
	// 受入基準 1・2: 2:00〜3:00 と 5:00〜6:00 を消すと、0:00〜2:00、3:00〜5:00、6:00〜10:00 が残る（合計 8 分）
	got := Complement([][2]int{{120, 180}, {300, 360}}, 0, 600)
	want := [][2]int{{0, 120}, {180, 300}, {360, 600}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("残る区間 %v、期待 %v", got, want)
	}
	total := 0
	for _, r := range got {
		total += r[1] - r[0]
	}
	if total != 480 {
		t.Errorf("合計 %d 秒、期待 480 秒", total)
	}
}

func TestComplementOverlap(t *testing.T) {
	// 受入基準 3: 2:00〜4:00 と 3:00〜5:00 は 2:00〜5:00 として除かれる
	got := Complement([][2]int{{120, 240}, {180, 300}}, 0, 600)
	want := [][2]int{{0, 120}, {300, 600}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("残る区間 %v、期待 %v", got, want)
	}
}

func TestComplementAdjacent(t *testing.T) {
	// 隣り合う消す区間は 1 つにまとめ、長さ 0 の残りを作らない
	got := Complement([][2]int{{120, 180}, {180, 240}}, 0, 600)
	want := [][2]int{{0, 120}, {240, 600}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("残る区間 %v、期待 %v", got, want)
	}
}

func TestComplementOrder(t *testing.T) {
	// 受入基準 4: 追加の順番に依存しない
	a := Complement([][2]int{{300, 360}, {120, 180}}, 0, 600)
	b := Complement([][2]int{{120, 180}, {300, 360}}, 0, 600)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("順番で結果が変わる: %v / %v", a, b)
	}
}

func TestComplementAll(t *testing.T) {
	// 受入基準 5: 全体を消すと何も残らない
	if got := Complement([][2]int{{0, 600}}, 0, 600); len(got) != 0 {
		t.Fatalf("残る区間 %v、期待は空", got)
	}
}

func TestComplementInvert(t *testing.T) {
	// 受入基準 6: 残す 2:00〜8:00 を反転すると、消す 0:00〜2:00 と 8:00〜末尾。もう一度反転すると元に戻る
	keep := [][2]int{{120, 480}}
	rm := Complement(keep, 0, 600)
	if want := [][2]int{{0, 120}, {480, 600}}; !reflect.DeepEqual(rm, want) {
		t.Fatalf("反転 %v、期待 %v", rm, want)
	}
	if back := Complement(rm, 0, 600); !reflect.DeepEqual(back, keep) {
		t.Fatalf("2 回反転 %v、期待 %v", back, keep)
	}
}

func TestComplementEdges(t *testing.T) {
	// 先頭・末尾にかかる区間、範囲外にはみ出す区間、長さ 0 の区間
	got := Complement([][2]int64{{-10, 60}, {500, 700}, {200, 200}}, 0, 600)
	want := [][2]int64{{60, 500}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("残る区間 %v、期待 %v", got, want)
	}
	if got := Complement[int](nil, 0, 600); !reflect.DeepEqual(got, [][2]int{{0, 600}}) {
		t.Fatalf("消す区間なしで %v", got)
	}
}

func TestMergeRangesKeepsInput(t *testing.T) {
	in := [][2]int{{300, 360}, {120, 180}}
	MergeRanges(in)
	if !reflect.DeepEqual(in, [][2]int{{300, 360}, {120, 180}}) {
		t.Fatalf("元のスライスが変わった: %v", in)
	}
}
