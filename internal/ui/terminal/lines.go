package terminal

import "strings"

func Done(text string) string {
	return Success.Render(SymbolDone) + " " + text
}

func Failed(text string) string {
	return Danger.Render(SymbolFailed) + " " + text
}

func Warn(text string) string {
	return Warning.Render(SymbolWarn) + " " + text
}

func Step(text string) string {
	if strings.HasPrefix(text, "deploy failed") {
		return Danger.Render(SymbolFailed + " " + text)
	}
	return Muted.Render(SymbolStep) + " " + text
}

func Hint(lead, command string) string {
	return "  " + Muted.Render(lead) + " " + command
}

func Note(text string) string {
	return "  " + Muted.Render(text)
}

func Heading(name, more string) string {
	return Bold.Render(name) + Muted.Render(more)
}

func Item(text, more string) string {
	if more == "" {
		return "  " + text
	}
	return "  " + text + "  " + Muted.Render(more)
}
