package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 橋渡しの JSON の受け答えを、合成した録画で確かめる（Swift の画面が使う流れ）。

func do(t *testing.T, req string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(call([]byte(req)), &out); err != nil {
		t.Fatalf("%s: %v", req, err)
	}
	return out
}

func wait(t *testing.T, id float64) map[string]any {
	t.Helper()
	for range 600 {
		p := do(t, `{"op":"poll","id":`+jsonNum(id)+`}`)
		if p["done"] == true {
			return p
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("仕事が終わらない")
	return nil
}

func jsonNum(v float64) string { b, _ := json.Marshal(v); return string(b) }

func TestBridgeFlow(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg が無い")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "in.ts")
	if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30000/1001",
		"-t", "6", "-c:v", "mpeg2video", "-g", "15", "-bf", "2", "-f", "mpegts", src).CombinedOutput(); err != nil {
		t.Skipf("合成映像を作れない: %v %s", err, out)
	}
	if r := do(t, `{"op":"init","lang":"ja"}`); r["ffmpeg"] == "" || r["lang"] != "ja" {
		t.Fatalf("init %v", r)
	}
	if r := do(t, `{"op":"state"}`); r["error"] == nil {
		t.Error("開く前に state が通った")
	}
	open := do(t, `{"op":"open","path":`+quote(src)+`}`)
	res := wait(t, open["job"].(float64))
	file := res["result"].(map[string]any)
	if len(file["keyTimes"].([]any)) < 10 || !strings.Contains(file["info"].(string), "MPEG-2") {
		t.Fatalf("開いた結果 %v", file)
	}
	// 字幕: 合成した録画には無いので、読み終わると空の一覧
	lc := do(t, `{"op":"loadCaptions"}`)
	wait(t, lc["job"].(float64))
	if cl := do(t, `{"op":"captionList","query":""}`); cl["loaded"] != true || len(cl["items"].([]any)) != 0 {
		t.Errorf("字幕の一覧 %v", cl)
	}
	st := do(t, `{"op":"step","d":3}`)
	if st["cur"] != 3.0 || !strings.Contains(st["posText"].(string), "キーフレーム 4 /") {
		t.Errorf("→ 3 回のあと %v", st["posText"])
	}
	do(t, `{"op":"setIn"}`)
	do(t, `{"op":"goTo","pos":6}`)
	do(t, `{"op":"setOut"}`)
	st = do(t, `{"op":"addSeg"}`)
	if segs := st["segs"].([]any); len(segs) != 1 {
		t.Fatalf("区間 %v", segs)
	}
	if r := do(t, `{"op":"addSeg","x":1}`); r["error"] != nil {
		t.Errorf("同じ区間をもう一度足せない: %v", r)
	}
	do(t, `{"op":"delSeg","index":1}`)
	// サムネイル一覧: 幅 1900・高さ 90・16:9 なら 11 枚
	if st := do(t, `{"op":"stripLayout","w":1900,"h":90,"aspect":1.7777,"gap":6}`); len(st["strip"].([]any)) != 11 {
		t.Errorf("一覧の数 %d", len(st["strip"].([]any)))
	}
	if pa := do(t, `{"op":"playArgs","t":1.5,"w":641,"h":361}`); pa["w"] != 640.0 || len(pa["video"].([]any)) == 0 || len(pa["audio"].([]any)) == 0 {
		t.Errorf("再生の引数 %v", pa)
	}
	if pa := do(t, `{"op":"playAt","t":3.2}`); len(pa["strip"].([]any)) != 11 || pa["screen"] != nil {
		t.Errorf("再生中の一覧と字幕 %v", pa)
	}
	pv := do(t, `{"op":"preview","pos":3,"width":320}`)
	if pv["w"] != 320.0 || pv["rgb"] == nil {
		t.Errorf("プレビュー %v", pv["w"])
	}
	out := filepath.Join(dir, "out.ts")
	pl := do(t, `{"op":"plan","format":"ts","out":`+quote(out)+`}`)
	if pl["initial"] != "in_cut.ts" || len(pl["outs"].([]any)) != 1 {
		t.Errorf("計画 %v", pl)
	}
	ex := do(t, `{"op":"export","format":"ts","out":`+quote(out)+`}`)
	if r := wait(t, ex["job"].(float64)); r["error"] != nil {
		t.Fatalf("書き出し %v", r)
	}
	// スマートカット: フレームを読んでからオンにする
	sm := do(t, `{"op":"smart","on":true}`)
	if id, ok := sm["job"].(float64); ok {
		wait(t, id)
		sm = do(t, `{"op":"smart","on":true}`)
	}
	if sm["smart"] != true || !strings.Contains(sm["posText"].(string), "フレーム") {
		t.Errorf("スマートカット %v", sm["posText"])
	}
	ex = do(t, `{"op":"export","format":"same","out":`+quote(filepath.Join(dir, "smart.ts"))+`}`)
	if r := wait(t, ex["job"].(float64)); r["error"] != nil {
		t.Fatalf("スマートカットの書き出し %v", r)
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }
