package daemon

import (
	"os"
	"testing"
)

func TestRestoreEnvFileDoesNotCreateEmptyFile(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeEnv(a.envFile("shop"), map[string]string{"A": "1"}); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreEnvFile("shop", nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.envFile("shop")); !os.IsNotExist(err) {
		t.Fatalf("expected app.env to be removed on rollback, stat err = %v", err)
	}
}
