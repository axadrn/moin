package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPreviousRelease skips releases with the live images, like a restart,
// and failed ones.
func TestPreviousRelease(t *testing.T) {
	a := newApps(t.TempDir())
	release := func(number int, kind, image string) {
		dir := a.releaseDir("shop", number)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "kind"), []byte(kind), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "compose.json"), []byte(`{"services": {"web": {"image": "`+image+`"}}}`), 0o600)
	}
	release(1, releaseBuild, "shop:1")
	release(2, releaseBuild, "shop:2")
	release(3, releaseFailed, "shop:3")
	release(4, releaseBuild, "shop:4")
	release(5, releaseApply, "shop:4")
	if got := a.previousRelease("shop", 5); got != 2 {
		t.Errorf("previous of v5 = v%d, want v2: v4 runs the same images, v3 failed", got)
	}
	if got := a.previousRelease("shop", 1); got != 0 {
		t.Errorf("previous of v1 = v%d, want none", got)
	}
	if got := a.releasesText("shop"); got != "v1, v2, v4, v5" {
		t.Errorf("releases = %q", got)
	}
}
