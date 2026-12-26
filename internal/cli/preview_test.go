package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func runPreviewAction(ctx context.Context, actionName string, args []string, stdin string, stdout *bytes.Buffer) error {
	for _, action := range previewThing.Actions {
		if action.Name != actionName {
			continue
		}
		call, err := parse(previewThing, action, args, strings.NewReader(stdin), stdout)
		if err != nil {
			return err
		}
		if action.Check != nil {
			if err := action.Check(call); err != nil {
				return err
			}
		}
		return action.Run(ctx, call)
	}
	return errors.New("unknown preview action")
}

func TestPreviewAddValidationAndPayload(t *testing.T) {
	runs, _ := fakeServer(t, `{"repo":"git@github.com:you/shop.git","domain":"preview.example.com","base":"main","public_key":"ssh-ed25519 AAAA"}`)
	var out bytes.Buffer
	err := runPreviewAction(context.Background(), "add", []string{"--repo", "https://github.com/you/shop.git", "--app", "shop", "--server", "prod"}, "", &out)
	if err == nil || readFile(t, runs) != "" {
		t.Fatalf("missing --domain: err=%v, ran=%q", err, readFile(t, runs))
	}

	const secret = "s3cret"
	runs, _ = fakeServer(t, `{}`)
	out.Reset()
	err = runPreviewAction(context.Background(), "add", []string{"--domain", "preview.example.com", "--repo", "https://ada:" + secret + "@github.com/you/shop.git", "--app", "shop", "--server", "prod"}, "", &out)
	if !errors.Is(err, daemon.ErrRepoWithSecret) || strings.Contains(err.Error()+out.String(), secret) || readFile(t, runs) != "" {
		t.Fatalf("repo with secret: err=%v, out=%q, ran=%q", err, out.String(), readFile(t, runs))
	}

	runs, _ = fakeServer(t, `{}`)
	out.Reset()
	err = runPreviewAction(context.Background(), "add", []string{"--domain", "preview.example.com", "--repo", "shop", "--app", "shop", "--server", "prod"}, "", &out)
	if !errors.Is(err, daemon.ErrInvalidRepo) || readFile(t, runs) != "" {
		t.Fatalf("malformed repo: err=%v, ran=%q", err, readFile(t, runs))
	}

	runs, stdin := fakeServer(t, `{"repo":"git@github.com:you/shop.git","domain":"preview.example.com","base":"main","public_key":"ssh-ed25519 AAAA","branches":{"feat/a":"1234567"}}`)
	out.Reset()
	err = runPreviewAction(context.Background(), "add", []string{"--domain", "preview.example.com", "--repo", "https://github.com/you/shop.git", "--base", "main", "--app", "shop", "--server", "prod"}, "", &out)
	if err != nil {
		t.Fatalf("valid preview add failed: %v, out=%s", err, out.String())
	}
	sent := readFile(t, stdin)
	if !strings.Contains(sent, `"domain":"preview.example.com"`) || !strings.Contains(sent, `"repo":"git@github.com:you/shop.git"`) || !strings.Contains(sent, `"base":"main"`) {
		t.Fatalf("payload sent = %q", sent)
	}
	ran := readFile(t, runs)
	if !strings.Contains(ran, "preview set shop") || !strings.Contains(ran, "preview check shop") {
		t.Fatalf("commands ran = %q", ran)
	}
}

func TestPreviewShowAndRm(t *testing.T) {
	fakeServer(t, `{"app":"shop","repo":"git@github.com:you/shop.git","domain":"preview.example.com","base":"main","previews":[{"app":"shop-feat-login-1a2b","branch":"feat/login","domain":"shop-feat-login-1a2b.preview.example.com","commit":"abc1234567","running":true}]}`)
	var out bytes.Buffer
	if err := runPreviewAction(context.Background(), "", []string{"--app", "shop", "--server", "prod"}, "", &out); err != nil {
		t.Fatalf("preview show: %v", err)
	}
	for _, want := range []string{"*.preview.example.com", "feat/login", "https://shop-feat-login-1a2b.preview.example.com", "abc1234", "running"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("preview output missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	if err := runPreviewAction(context.Background(), "", []string{"--app", "shop", "--server", "prod", "--json"}, "", &out); err != nil {
		t.Fatalf("preview --json: %v", err)
	}
	var got []appPreview
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if len(got) != 1 || len(got[0].Previews) != 1 || got[0].Previews[0].Branch != "feat/login" {
		t.Fatalf("json previews = %+v", got)
	}

	runs, _ := fakeServer(t, `{"repo":"git@github.com:you/shop.git","domain":"preview.example.com","base":"main"}`)
	out.Reset()
	if err := runPreviewAction(context.Background(), "rm", []string{"--app", "shop", "--server", "prod", "--yes"}, "", &out); err != nil {
		t.Fatalf("preview rm: %v", err)
	}
	if !strings.Contains(readFile(t, runs), "preview rm shop") {
		t.Fatalf("preview rm commands = %q", readFile(t, runs))
	}
}

func TestOnServerPreview(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("no ssh-keygen")
	}
	dir := t.TempDir()
	appDir := filepath.Join(dir, "apps", "shop")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "app.json"), []byte(`{"current":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	payload := `{"repo":"git@github.com:you/shop.git","domain":"preview.example.com","base":"main"}`
	if err := onServerPreview(t.Context(), dir, []string{"set", "shop"}, strings.NewReader(payload), &out); err != nil {
		t.Fatalf("onServerPreview set: %v", err)
	}
	var setResp daemon.Preview
	if err := json.Unmarshal(out.Bytes(), &setResp); err != nil {
		t.Fatal(err)
	}
	if setResp.Domain != "preview.example.com" || setResp.PublicKey == "" {
		t.Fatalf("setResp = %+v", setResp)
	}

	out.Reset()
	if err := onServerPreview(t.Context(), dir, []string{"show", "shop"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("onServerPreview show: %v", err)
	}
	var showResp daemon.PreviewStatus
	if err := json.Unmarshal(out.Bytes(), &showResp); err != nil {
		t.Fatal(err)
	}
	if showResp.Domain != "preview.example.com" || showResp.Base != "main" {
		t.Fatalf("showResp = %+v", showResp)
	}

	out.Reset()
	if err := onServerPreview(t.Context(), dir, []string{"rm", "shop"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("onServerPreview rm: %v", err)
	}

	if err := onServerPreview(t.Context(), dir, []string{"bogus"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("expected usage error for bogus subcommand")
	}
}

func TestRemoveConfirmWarnsAboutPreviewVolumes(t *testing.T) {
	fakeServer(t, `{}`)
	var out bytes.Buffer
	err := runPreviewAction(context.Background(), "rm", []string{"--app", "shop", "--server", "prod"}, "", &out)
	if err == nil || !strings.Contains(err.Error(), "volumes") || !strings.Contains(err.Error(), "main app") {
		t.Fatalf("preview rm prompt err = %v, want honest warning about preview volumes and main app", err)
	}

	out.Reset()
	err = run(context.Background(), []string{"app", "rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "preview volumes") || !strings.Contains(err.Error(), "own volumes") {
		t.Fatalf("app rm prompt err = %v, want honest warning about preview volumes and app's own volumes", err)
	}
}
