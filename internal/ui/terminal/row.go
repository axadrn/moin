package terminal

// Row is one row of a list you move through, like the rows of a picker
// or the apps of the TUI: the selected one has ▌ before it and is bold.
func Row(text string, selected bool) string {
	if selected {
		return SymbolSelected + " " + Bold.Render(text)
	}
	return "  " + text
}
