package terminal

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestWarmVintagePaletteAndTransparency(t *testing.T) {
	defer setGrays(func(g gray) string { return g.either })

	assertColor := func(label string, got, want color.Color) {
		t.Helper()
		gr, gg, gb, ga := got.RGBA()
		wr, wg, wb, wa := want.RGBA()
		if gr != wr || gg != wg || gb != wb || ga != wa {
			t.Errorf("%s = (%d,%d,%d,%d), want (%d,%d,%d,%d)", label, gr, gg, gb, ga, wr, wg, wb, wa)
		}
	}

	assertNoBG := func(name string, style lipgloss.Style) {
		t.Helper()
		if _, ok := style.GetBackground().(lipgloss.NoColor); !ok {
			t.Errorf("%s set a background color %v, want transparent", name, style.GetBackground())
		}
	}

	cases := []struct {
		name    string
		dark    bool
		muted   string
		dim     string
		line    string
		border  string
		success string
		warning string
		danger  string
	}{
		{"light", false, "#6b685f", "#9e9a8f", "#e3dfd5", "#d5d0c4", "#2f7d4c", "#a66d1f", "#b83b32"},
		{"dark", true, "#9a968b", "#5e5b54", "#2b2a27", "#3a3834", "#63b57f", "#d9a441", "#e06c62"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			SetDark(tc.dark)
			assertColor("Muted", Muted.GetForeground(), lipgloss.Color(tc.muted))
			assertColor("Dim", Dim.GetForeground(), lipgloss.Color(tc.dim))
			assertColor("Line", Line, lipgloss.Color(tc.line))
			assertColor("Border", Border, lipgloss.Color(tc.border))
			assertColor("Success", Success.GetForeground(), lipgloss.Color(tc.success))
			assertColor("Warning", Warning.GetForeground(), lipgloss.Color(tc.warning))
			assertColor("Danger", Danger.GetForeground(), lipgloss.Color(tc.danger))
			for name, style := range map[string]lipgloss.Style{
				"Muted":   Muted,
				"Dim":     Dim,
				"Success": Success,
				"Warning": Warning,
				"Danger":  Danger,
			} {
				assertNoBG(name, style)
			}
		})
	}
}
