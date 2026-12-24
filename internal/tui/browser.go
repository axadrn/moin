package tui

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

var launchBrowser = openBrowser

func docsBase() string {
	return "https://" + build.Name + ".run/docs"
}

func (m *model) contextDocsURL() string {
	base := docsBase()
	switch m.tab {
	case appsTab:
		switch m.appTab {
		case appEnvSubTab:
			return base + "/deploy#env-vars"
		case appDomainsSubTab:
			return base + "/deploy#domains"
		case appBackupsSubTab:
			return base + "/backups"
		case appDeploysSubTab:
			return base + "/deploy#roll-back"
		case appSettingsSubTab:
			return base + "/deploy#password"
		default:
			return base + "/deploy"
		}
	case serversTab:
		switch m.serverTab {
		case serverAccessSubTab:
			return base + "/teams"
		case serverSettingsSubTab:
			return base + "/config"
		default:
			return base + "/security"
		}
	case backupsTab:
		return base + "/backups"
	case catalogTab:
		return base + "/catalog"
	case cloudTab:
		return base + "/cloud"
	default:
		return base
	}
}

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
