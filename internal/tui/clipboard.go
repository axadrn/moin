package tui

import (
	"encoding/base64"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

var copyText = writeClipboard

func writeClipboard(text string) error {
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
			return nil
		}
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	_, err := os.Stdout.WriteString("\x1b]52;c;" + encoded + "\x07")
	return err
}
