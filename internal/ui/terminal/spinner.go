package terminal

import (
	"time"

	"github.com/axadrn/moin/internal/human"
)

// frames are the running symbol, turning.
var frames = []string{"◐", "◓", "◑", "◒"}

// Spinner is the running symbol at frame, for waits on a terminal. The
// caller counts the frames, about ten a second.
func Spinner(frame int) string {
	return frames[frame%len(frames)]
}

// Took is how long something took, muted, after its line. Under a second
// it says nothing.
func Took(took time.Duration) string {
	if took < time.Second {
		return ""
	}
	return Muted.Render("  " + human.Duration(took))
}
