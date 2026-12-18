package terminal

import (
	"time"

	"github.com/axadrn/moin/internal/human"
)

var frames = []string{"◐", "◓", "◑", "◒"}

func Spinner(frame int) string {
	return Warning.Render(frames[frame%len(frames)])
}

func Busy(frame int, text string) string {
	return Warning.Render(frames[frame%len(frames)] + " " + text)
}

func Took(took time.Duration) string {
	if took < time.Second {
		return ""
	}
	return Muted.Render("  " + human.Duration(took))
}
