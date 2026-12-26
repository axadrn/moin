package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	tunnelImage      = "cloudflare/cloudflared:2026.10.3"
	tunnelEntrypoint = "tunnel"
	tunnelPort       = "8080"
)

var (
	tunnelWait = 45 * time.Second
	tunnelPoll = 2 * time.Second
)

func (s *security) tunnelLockFile() string {
	return s.apps.lockFile(".tunnel")
}

func (s *security) syncTunnel(ctx context.Context) error {
	unlock, err := fileLock(s.tunnelLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	config, _, err := loadSecurity()
	if err != nil {
		return err
	}
	return s.ensureTunnel(ctx, config.TunnelToken)
}

func (s *security) ensureTunnel(ctx context.Context, token string) error {
	running, err := s.apps.output(ctx, "docker", "inspect", "-f", "{{.State.Running}} {{.Config.Image}} {{index .Config.Labels \""+labelToken+"\"}}", tunnelName)
	want := "true " + tunnelImage + " " + tokenLabel(token)
	if err == nil && strings.TrimSpace(running) == want && token != "" {
		return nil
	}
	if err == nil {
		_, _ = s.apps.output(ctx, "docker", "rm", "-f", tunnelName)
	}
	if token == "" {
		return nil
	}
	_, err = s.apps.outputEnv(ctx, []string{"TUNNEL_TOKEN=" + token}, "docker", "run", "-d", "--name", tunnelName, "--restart", "unless-stopped",
		"--network", proxyNetwork,
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true",
		"--label", labelToken+"="+tokenLabel(token),
		"-e", "TUNNEL_TOKEN",
		tunnelImage, "tunnel", "--no-autoupdate", "run")
	if err != nil {
		return fmt.Errorf("Cloudflare Tunnel: %w", err)
	}
	return nil
}

func waitTunnel(ctx context.Context) error {
	waitCtx, cancel := context.WithTimeout(ctx, tunnelWait)
	defer cancel()
	ticker := time.NewTicker(tunnelPoll)
	defer ticker.Stop()
	for waitCtx.Err() == nil {
		if tunnelConnected(waitCtx) {
			return nil
		}
		select {
		case <-waitCtx.Done():
		case <-ticker.C:
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("cloudflared did not reach Cloudflare with that token, so the web stays where it is. See the tunnel in your Cloudflare dashboard")
}

func tunnelConnected(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "docker", "inspect", "-f", "{{.State.Running}} {{.State.StartedAt}}", tunnelName).Output()
	if err != nil {
		return false
	}
	running, startedAt, ok := strings.Cut(strings.TrimSpace(string(out)), " ")
	if !ok || running != "true" || startedAt == "" {
		return false
	}
	logs, err := exec.CommandContext(ctx, "docker", "logs", "--since", startedAt, tunnelName).CombinedOutput()
	return err == nil && strings.Contains(string(logs), "Registered tunnel connection")
}

func tokenLabel(token string) string {
	if token == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(token)))[:12]
}

func validTunnelToken(token string) bool {
	body, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		body, err = base64.RawStdEncoding.DecodeString(token)
	}
	var fields struct {
		Tunnel string `json:"t"`
	}
	return err == nil && json.Unmarshal(body, &fields) == nil && fields.Tunnel != ""
}
