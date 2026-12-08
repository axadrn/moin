package terminal

import (
	"time"

	"github.com/axadrn/moin/internal/human"
)

// frames are the running symbol, turning.
var frames = []string{"◐", "◓", "◑", "◒"}

// Spinner is the running symbol at frame, in the running color, for
// waits on a terminal. The caller counts the frames, about ten a second.
func Spinner(frame int) string {
	return Warning.Render(frames[frame%len(frames)])
}

// Busy is the badge of something running, with its turning symbol at
// frame, like "◐ asking".
func Busy(frame int, text string) string {
	return Warning.Render(frames[frame%len(frames)] + " " + text)
}

// Took is how long something took, muted, after its line. Under a second
// it says nothing.
func Took(took time.Duration) string {
	if took < time.Second {
		return ""
	}
	return Muted.Render("  " + human.Duration(took))
}
