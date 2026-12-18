package terminal

func Row(text string, selected bool) string {
	if selected {
		return SymbolSelected + " " + Bold.Render(text)
	}
	return "  " + text
}
