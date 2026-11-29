package core

import "sort"

// Pos は区間の端を表す値（キーフレーム境界の番号、パケット位置、または秒）。
type Pos interface{ ~int | ~int64 | ~float64 }

// MergeRanges は区間を時刻順に並べ、重なる区間と隣り合う区間を 1 つにまとめる。
// 長さが 0 以下の区間は捨てる。元のスライスは変更しない。
// 仕様: docs/spec/remove-mode.md#書き出し
func MergeRanges[T Pos](rs [][2]T) [][2]T {
	var v [][2]T
	for _, r := range rs {
		if r[1] > r[0] {
			v = append(v, r)
		}
	}
	sort.Slice(v, func(i, j int) bool { return v[i][0] < v[j][0] })
	var out [][2]T
	for _, r := range v {
		if n := len(out); n > 0 && r[0] <= out[n-1][1] {
			if r[1] > out[n-1][1] {
				out[n-1][1] = r[1]
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// Complement は [start, end) のうち、rs のどれにも含まれない部分を時刻順に返す。
// 消す区間から残す区間を求めるのにも、モード切り替え時の反転にも使う。
// rs がすべてを覆うときは空を返す。
// 仕様: docs/spec/remove-mode.md#書き出し
// 仕様: docs/spec/remove-mode.md#モードの切り替え
func Complement[T Pos](rs [][2]T, start, end T) [][2]T {
	var out [][2]T
	cur := start
	for _, r := range MergeRanges(rs) {
		a, b := max(r[0], start), min(r[1], end)
		if b <= a {
			continue
		}
		if a > cur {
			out = append(out, [2]T{cur, a})
		}
		cur = max(cur, b)
	}
	if cur < end {
		out = append(out, [2]T{cur, end})
	}
	return out
}
