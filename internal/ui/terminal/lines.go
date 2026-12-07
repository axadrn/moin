package terminal

import "strings"

// The lines that say how something went, one look each, in the CLI and
// the TUI alike. Each returns the line; the caller writes it.

// Done is a result that worked: ✓ and the text.
func Done(text string) string {
	return Success.Render(SymbolDone) + " " + text
}

// Failed is a result that did not work: ✗ and the text.
func Failed(text string) string {
	return Danger.Render(SymbolFailed) + " " + text
}

// Warn is something that needs you: ! and the text.
func Warn(text string) string {
	return Warning.Render(SymbolWarn) + " " + text
}

// Step is a step on the way: → and the text. A step of a deploy that
// failed is ✗ and the text, in the failed color.
func Step(text string) string {
	if strings.HasPrefix(text, "deploy failed") {
		return Danger.Render(SymbolFailed + " " + text)
	}
	return Muted.Render(SymbolStep) + " " + text
}

// Hint is the next thing to do, under a result: the lead muted, then
// the command, which the caller renders.
func Hint(lead, command string) string {
	return "  " + Muted.Render(lead) + " " + command
}

// Note is a quiet line under a heading or a result, like "No env vars.".
func Note(text string) string {
	return "  " + Muted.Render(text)
}

// Heading names what the lines under it are about: the name bold, more
// muted after it, like "shop on web-1".
func Heading(name, more string) string {
	return Bold.Render(name) + Muted.Render(more)
}

// Item is one thing under a heading: indented, more muted after it, like
// "ghcr.io  as ada".
func Item(text, more string) string {
	if more == "" {
		return "  " + text
	}
	return "  " + text + "  " + Muted.Render(more)
}
