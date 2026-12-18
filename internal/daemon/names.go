package daemon

import (
	"cmp"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

const (
	ourName = build.Name

	proxyName     = ourName + "-traefik"
	proxyNetwork  = ourName + "-proxy"
	tunnelName    = ourName + "-cloudflared"
	firewallTable = ourName

	labelMode  = ourName + ".mode"
	labelSetup = ourName + ".setup"
	labelToken = ourName + ".token"
	labelApp   = ourName + ".app"
)

func project(app string) string { return ourName + "-" + app }

func tempName(what string) string { return ourName + "-" + what }

func appCommand(app string, words ...string) string {
	config, _ := readConfig()
	line := append([]string{ourName}, words...)
	return strings.Join(append(line, "--app", app, "--server", cmp.Or(config.Name, "<server>")), " ")
}

func serverCommand(server string, words ...string) string {
	line := append([]string{ourName}, words...)
	return strings.Join(append(line, "--server", cmp.Or(server, "<server>")), " ")
}
