package tui

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/axadrn/moin/internal/docsurl"
)

var launchBrowser = openBrowser

func (m *model) contextDocsURL() string {
	switch m.tab {
	case appsTab:
		switch m.appTab {
		case appEnvSubTab:
			return docsurl.URL("env")
		case appDomainsSubTab:
			return docsurl.URL("domains")
		case appBackupsSubTab:
			return docsurl.URL("backups")
		case appDeploysSubTab:
			return docsurl.URL("deploys")
		case appSettingsSubTab:
			return docsurl.URL("settings")
		default:
			return docsurl.URL("apps")
		}
	case serversTab:
		switch m.serverTab {
		case serverTopSubTab:
			return docsurl.URL("top")
		case serverHistorySubTab:
			return docsurl.URL("history")
		case serverAccessSubTab:
			return docsurl.URL("access")
		case serverSettingsSubTab:
			return docsurl.URL("server-settings")
		default:
			return docsurl.URL("servers")
		}
	case backupsTab:
		return docsurl.URL("backups")
	case catalogTab:
		return docsurl.URL("catalog")
	case cloudTab:
		switch m.selectedCloud {
		case "@status":
			return docsurl.URL("status-pages")
		case "@heartbeats":
			return docsurl.URL("heartbeats")
		default:
			return docsurl.URL("cloud")
		}
	default:
		return docsurl.URL("")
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
