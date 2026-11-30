package smartcut

import (
	"os"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/testts"
)

// TestMain は、テストのあとで、合成したテスト用の TS を消す。
func TestMain(m *testing.M) {
	code := m.Run()
	testts.Cleanup()
	os.Exit(code)
}
