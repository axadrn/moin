package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/human"
)

const keyExpiryWarning = 14 * 24 * time.Hour

type Tailnet struct {
	IP        string    `json:"ip"`
	Name      string    `json:"name"`
	KeyExpiry time.Time `json:"key_expiry,omitzero"`
}

func tailscaleStatus(ctx context.Context) (string, Tailnet) {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return "", Tailnet{}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, err := exec.CommandContext(ctx, "tailscale", "status", "--json").Output()
	if err != nil {
		return "", Tailnet{}
	}
	return parseTailscaleStatus(body)
}

func parseTailscaleStatus(body []byte) (string, Tailnet) {
	var status struct {
		BackendState string
		Self         struct {
			DNSName      string
			TailscaleIPs []string
			KeyExpiry    *time.Time
		}
	}
	if json.Unmarshal(body, &status) != nil {
		return "", Tailnet{}
	}
	if status.BackendState != "Running" {
		return status.BackendState, Tailnet{}
	}
	tailnet := Tailnet{Name: strings.TrimSuffix(status.Self.DNSName, ".")}
	if status.Self.KeyExpiry != nil {
		tailnet.KeyExpiry = *status.Self.KeyExpiry
	}
	for _, ip := range status.Self.TailscaleIPs {
		if !strings.Contains(ip, ":") {
			tailnet.IP = ip
			break
		}
	}
	return status.BackendState, tailnet
}

func TailnetOnServer(ctx context.Context) Tailnet {
	_, tailnet := tailscaleStatus(ctx)
	return tailnet
}

type tailnetNeed struct{ key, title, text, command string }

func tailnetNeeds(ctx context.Context, now time.Time) []tailnetNeed {
	config, _, _ := loadSecurity()
	if !config.SSHOnTailscale {
		return nil
	}
	state, tailnet := tailscaleStatus(ctx)
	return needsOf(state, tailnet, now)
}

func needsOf(state string, tailnet Tailnet, now time.Time) []tailnetNeed {
	if state != "Running" {
		return []tailnetNeed{{
			key:     "tailnet/down",
			title:   "Tailscale does not run. SSH only comes through it",
			text:    "In your provider's web console, start it with `tailscale up`, or open " + sshPortLabel() + " with `" + installedPath + " daemon unlock`.",
			command: "tailscale up",
		}}
	}
	if !tailnet.KeyExpiry.IsZero() && tailnet.KeyExpiry.Sub(now) < keyExpiryWarning {
		return []tailnetNeed{{
			key:     "tailnet/key",
			title:   "the Tailscale key expires on " + human.Day(tailnet.KeyExpiry) + ". Then SSH through the tailnet stops",
			text:    KeyExpiryHint(tailnet.Name),
			command: tailscaleMachines,
		}}
	}
	return nil
}

const tailscaleMachines = "https://login.tailscale.com/admin/machines"

func KeyExpiryHint(name string) string {
	machine, _, _ := strings.Cut(name, ".")
	if machine == "" {
		machine = "the server"
	}
	return "Turn off key expiry for it: Tailscale admin console, Machines, " + machine + ", the ⋯ menu, Disable key expiry."
}

func tailnetProblems(ctx context.Context, server string) map[string]alert.Message {
	problems := map[string]alert.Message{}
	for _, need := range tailnetNeeds(ctx, time.Now()) {
		problems[need.key] = alert.Message{Server: server, Title: need.title, Text: need.text}
	}
	return problems
}

func tailnetStatusNeeds(ctx context.Context, server string) []Need {
	var needs []Need
	for _, need := range tailnetNeeds(ctx, time.Now()) {
		needs = append(needs, Need{Text: server + ": " + need.title + ".", Command: need.command})
	}
	return needs
}

func JoinTailnetOnServer(ctx context.Context, authKey string, out io.Writer) (Tailnet, error) {
	if tailnet := TailnetOnServer(ctx); tailnet.IP != "" {
		return tailnet, nil
	}
	if _, err := exec.LookPath("tailscale"); err != nil {
		fmt.Fprintln(out, "installing Tailscale")
		install := exec.CommandContext(ctx, "sh", "-c", "curl -fsSL https://tailscale.com/install.sh | sh")
		if output, err := install.CombinedOutput(); err != nil {
			return Tailnet{}, fmt.Errorf("install Tailscale: %s", cmp.Or(lastLine(string(output)), err.Error()))
		}
	}
	args := []string{"up", "--timeout=5m"}
	if config, err := LoadConfig(); err == nil && config.Name != "" {
		args = append(args, "--hostname="+config.Name)
	}
	if authKey != "" {
		keyFile, err := os.CreateTemp("", tempName("tailscale-key-*"))
		if err != nil {
			return Tailnet{}, err
		}
		defer os.Remove(keyFile.Name())
		_, err = keyFile.WriteString(authKey)
		if err = errors.Join(err, keyFile.Close()); err != nil {
			return Tailnet{}, err
		}
		args = append(args, "--auth-key=file:"+keyFile.Name())
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	var said bytes.Buffer
	up := exec.CommandContext(ctx, "tailscale", args...)
	up.Stdout, up.Stderr = io.MultiWriter(out, &said), io.MultiWriter(out, &said)
	if err := up.Run(); err != nil {
		return Tailnet{}, fmt.Errorf("tailscale up: %s", cmp.Or(lastLine(said.String()), err.Error()))
	}
	tailnet := TailnetOnServer(ctx)
	if tailnet.IP == "" {
		return Tailnet{}, errors.New("Tailscale is up, but the server has no tailnet address")
	}
	return tailnet, nil
}
