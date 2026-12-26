package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseProcStatAndCPUPercent(t *testing.T) {
	sample1 := "cpu  100 20 30 800 50 0 0 0 10 5\ncpu0 50 10 15 400 25 0 0 0 5 2\n"
	sample2 := "cpu  200 20 80 1550 50 0 0 0 10 5\ncpu0 100 10 40 775 25 0 0 0 5 2\n"

	before, ok := parseProcStat(sample1)
	if !ok {
		t.Fatal("expected sample1 to parse")
	}
	if before.total != 1000 || before.idle != 850 {
		t.Fatalf("got before=%+v, want total=1000 idle=850", before)
	}

	after, ok := parseProcStat(sample2)
	if !ok {
		t.Fatal("expected sample2 to parse")
	}
	if after.total != 1900 || after.idle != 1600 {
		t.Fatalf("got after=%+v, want total=1900 idle=1600", after)
	}

	got := cpuPercent(before, after)
	if got != 16.7 {
		t.Fatalf("cpuPercent = %.1f, want 16.7", got)
	}
	if zero := cpuPercent(after, before); zero != 0 {
		t.Fatalf("cpuPercent with backwards delta = %.1f, want 0", zero)
	}
	if zero := cpuPercent(before, before); zero != 0 {
		t.Fatalf("cpuPercent with equal samples = %.1f, want 0", zero)
	}
	if _, ok := parseProcStat("intr 1 2 3\n"); ok {
		t.Fatal("expected missing cpu line to fail")
	}
}

func TestParseMemInfo(t *testing.T) {
	body := "MemTotal:       16384000 kB\nMemFree:         2048000 kB\nMemAvailable:    8192000 kB\n"
	used, total, ok := parseMemInfo(body)
	if !ok {
		t.Fatal("expected MemInfo to parse")
	}
	wantTotal := int64(16384000) * 1024
	wantUsed := int64(8192000) * 1024
	if total != wantTotal || used != wantUsed {
		t.Fatalf("got used=%d total=%d, want used=%d total=%d", used, total, wantUsed, wantTotal)
	}

	fallback := "MemTotal:       4096 kB\nMemFree:        1024 kB\n"
	used, total, ok = parseMemInfo(fallback)
	if !ok || total != 4096*1024 || used != 3072*1024 {
		t.Fatalf("fallback got used=%d total=%d ok=%v", used, total, ok)
	}

	if _, _, ok := parseMemInfo("MemFree: 1024 kB\n"); ok {
		t.Fatal("expected missing MemTotal to fail")
	}
}

func TestParseLoadAvg(t *testing.T) {
	load, ok := parseLoadAvg("0.42 0.35 0.28 1/234 56789\n")
	if !ok || load != 0.42 {
		t.Fatalf("got load=%v ok=%v, want 0.42 true", load, ok)
	}
	if _, ok := parseLoadAvg(""); ok {
		t.Fatal("expected empty loadavg to fail")
	}
	if _, ok := parseLoadAvg("bad 0.1 0.2"); ok {
		t.Fatal("expected invalid loadavg to fail")
	}
}

func TestParseDockerStats(t *testing.T) {
	raw := "a1b2c3d4e5f6\t12.34%\t128MiB / 2GiB\n" +
		"f6e5d4c3b2a1\t0.00%\t512KiB / 512MiB\n" +
		"112233445566\t--\t-- / --\n"
	stats := parseDockerStats(raw)
	if len(stats) != 3 {
		t.Fatalf("got %d entries, want 3", len(stats))
	}
	first := stats["a1b2c3d4e5f6"]
	if first.cpu != 12.34 || first.memUsed != 128<<20 || first.memLimit != 2<<30 {
		t.Fatalf("first = %+v", first)
	}
	second := stats["f6e5d4c3b2a1"]
	if second.cpu != 0 || second.memUsed != 512<<10 || second.memLimit != 512<<20 {
		t.Fatalf("second = %+v", second)
	}
	third := stats["112233445566"]
	if third.cpu != 0 || third.memUsed != 0 || third.memLimit != 0 {
		t.Fatalf("third = %+v", third)
	}
}

func TestParseSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"0B", 0, true},
		{"512B", 512, true},
		{"1KiB", 1024, true},
		{"1.5MiB", 1572864, true},
		{"2GiB", 2147483648, true},
		{"10kB", 10000, true},
		{"10KB", 10000, true},
		{"2.5MB", 2500000, true},
		{"1.5GB", 1500000000, true},
		{"128 MiB", 128 << 20, true},
		{"--", 0, false},
		{"", 0, false},
		{"-5MiB", 0, false},
		{"10XB", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseSize(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseSize(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestDirSizeAndAppDiskUsed(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "apps", "shop")
	if err := os.MkdirAll(filepath.Join(appDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "a.bin"), make([]byte, 120), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "sub", "b.bin"), make([]byte, 80), 0o600); err != nil {
		t.Fatal(err)
	}

	volumes := filepath.Join(dir, "volumes")
	volData := filepath.Join(volumes, "shop_db", "_data")
	if err := os.MkdirAll(volData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(volData, "data.db"), make([]byte, 300), 0o600); err != nil {
		t.Fatal(err)
	}

	prev := dockerVolumesDir
	dockerVolumesDir = volumes
	t.Cleanup(func() { dockerVolumesDir = prev })

	if got := appDiskUsed(appDir, "shop"); got != 500 {
		t.Fatalf("appDiskUsed = %d, want 500", got)
	}
}
