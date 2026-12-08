package terminal

import (
	"slices"
	"testing"
)

func TestText(t *testing.T) {
	for _, test := range []struct{ got, want string }{
		{Fit("hello world", 20), "hello world"},
		{Fit("hello world", 6), "hello…"},
		{Fit("hello", 0), ""},
		{Pad("ab", 4), "ab  "},
		{Pad("abcdef", 4), "abcdef"},
		{Spread("left", "right", 12), "left   right"},
		{Spread("left", "right", 8), "left"},
	} {
		if test.got != test.want {
			t.Errorf("got %q, want %q", test.got, test.want)
		}
	}
	if got := Wrap("one two three", 8); !slices.Equal(got, []string{"one two", "three"}) {
		t.Errorf("Wrap = %q", got)
	}
	if got := Hang("✗ ", "one two three four five six", 16); !slices.Equal(got, []string{"✗ one two three", "  four five six"}) {
		t.Errorf("Hang = %q", got)
	}
	if got := Hang("✗ ", "one two", 0); !slices.Equal(got, []string{"✗ one two"}) {
		t.Errorf("Hang without a width = %q", got)
	}
}
