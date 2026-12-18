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
	tunnelImage      = "cloudflare/cloudflared:2026.9.3"
	tunnelEntrypoint = "tunnel"
	tunnelPort       = "8080"
	tunnelWait       = 45 * time.Second
)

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
		"--label", labelToken+"="+tokenLabel(token),
		"-e", "TUNNEL_TOKEN",
		tunnelImage, "tunnel", "--no-autoupdate", "run")
	if err != nil {
		return fmt.Errorf("Cloudflare Tunnel: %w", err)
	}
	return nil
}

func waitTunnel(ctx context.Context) error {
	deadline := time.Now().Add(tunnelWait)
	for time.Now().Before(deadline) {
		logs, _ := exec.CommandContext(ctx, "docker", "logs", tunnelName).CombinedOutput()
		if strings.Contains(string(logs), "Registered tunnel connection") {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return errors.New("cloudflared did not reach Cloudflare with that token, so the web stays where it is. See the tunnel in your Cloudflare dashboard")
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
