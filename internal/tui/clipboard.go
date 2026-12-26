package tui

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
)

var copyText = writeClipboard

func writeClipboard(text string) (tea.Cmd, error) {
	type clipTool struct {
		ok   bool
		args []string
	}
	tools := []clipTool{
		{os.Getenv("WAYLAND_DISPLAY") != "", []string{"wl-copy"}},
		{os.Getenv("DISPLAY") != "", []string{"xclip", "-selection", "clipboard"}},
		{runtime.GOOS == "darwin", []string{"pbcopy"}},
	}
	for _, tool := range tools {
		if !tool.ok {
			continue
		}
		path, err := exec.LookPath(tool.args[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(path, tool.args[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return nil, nil
		}
	}
	return tea.SetClipboard(text), nil
}
