package tui

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

func openBrowser(url string) error {
	if !strings.HasPrefix(url, "https://") {
		return errors.New("not a web address")
	}
	if os.Getenv("SSH_CONNECTION") != "" {
		return errors.New("over ssh")
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display")
		}
		command = exec.Command("xdg-open", url)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}
