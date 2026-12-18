package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

const defaultCloudURL = "https://" + build.Name + ".run"

const cloudName = build.Name + " cloud"

func cloudURL() string {
	if address := build.Getenv("CLOUD_URL"); address != "" {
		return strings.TrimRight(address, "/")
	}
	return defaultCloudURL
}

type cloudSession struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func cloudSessionFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "cloud.json"), nil
}

var errNotSignedIn = fmt.Errorf("this laptop is not signed in to %s. `%s watcher connect --server <server>` signs it in", cloudName, build.Name)

var errSessionEnded = fmt.Errorf("your session at %s ended. `%s watcher connect --server <server>` signs this laptop in again", cloudName, build.Name)

func loadCloudSession() (cloudSession, error) {
	var session cloudSession
	file, err := cloudSessionFile()
	if err != nil {
		return session, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return session, errNotSignedIn
	}
	if err != nil {
		return session, err
	}
	if err := json.Unmarshal(data, &session); err != nil {
		return session, fmt.Errorf("%s: %w. Remove it and sign in again with `%s watcher connect --server <server>`", file, err, build.Name)
	}
	if session.URL != cloudURL() || session.Token == "" {
		return session, errNotSignedIn
	}
	return session, nil
}

func saveCloudSession(session cloudSession) error {
	file, err := cloudSessionFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return err
	}
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, file)
}

var cloudClient = &http.Client{Timeout: 30 * time.Second}

func (session cloudSession) call(ctx context.Context, method, path string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, session.URL+path, reader)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", build.Name+"/"+build.Version)
	if session.Token != "" {
		request.Header.Set("Authorization", "Bearer "+session.Token)
	}
	response, err := cloudClient.Do(request)
	if err != nil {
		return 0, fmt.Errorf("%s at %s: %w", cloudName, session.URL, err)
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusUnauthorized && session.Token != "":
		return response.StatusCode, errSessionEnded
	case response.StatusCode/100 != 2:
		answer, _ := io.ReadAll(io.LimitReader(response.Body, 300))
		return response.StatusCode, fmt.Errorf("%s answered HTTP %d: %s", cloudName, response.StatusCode, strings.TrimSpace(string(answer)))
	case out != nil && response.StatusCode != http.StatusAccepted && response.StatusCode != http.StatusNoContent:
		if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out); err != nil {
			return response.StatusCode, fmt.Errorf("%s answered something else than JSON: %w", cloudName, err)
		}
	}
	return response.StatusCode, nil
}

func cloudCall(ctx context.Context, stdin io.Reader, stdout io.Writer, method, path string, body, out any) (int, error) {
	session, err := loadCloudSession()
	status := 0
	if err == nil {
		status, err = session.call(ctx, method, path, body, out)
	}
	if errors.Is(err, errNotSignedIn) || errors.Is(err, errSessionEnded) {
		if !isTerminal(stdin) {
			return 0, fmt.Errorf("this laptop is not signed in to %s. Sign in on a terminal first: run this command there once", cloudName)
		}
		if session, err = cloudSignIn(ctx, stdout); err != nil {
			return 0, err
		}
		status, err = session.call(ctx, method, path, body, out)
	}
	return status, err
}

func cloudSignIn(ctx context.Context, stdout io.Writer) (cloudSession, error) {
	session := cloudSession{URL: cloudURL()}
	var login struct {
		Secret string `json:"secret"`
		Code   string `json:"code"`
		URL    string `json:"url"`
	}
	if _, err := session.call(ctx, http.MethodPost, "/api/cli/login", nil, &login); err != nil {
		return session, err
	}
	step(stdout, "Sign in to %s in the browser, and allow the code %s: %s", cloudName, terminal.Bold.Render(login.Code), login.URL)
	if strings.HasPrefix(login.URL, session.URL+"/") {
		openBrowser(login.URL)
	}

	var answer struct {
		Token string `json:"token"`
	}
	for {
		status, err := session.call(ctx, http.MethodPost, "/api/cli/login/finish", map[string]string{"secret": login.Secret}, &answer)
		if status == http.StatusGone {
			return session, errors.New("the sign-in ran out after 10 minutes. Run it again")
		}
		if err != nil {
			return session, err
		}
		if status == http.StatusOK {
			break
		}
		select {
		case <-ctx.Done():
			return session, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	session.Token = answer.Token
	if err := saveCloudSession(session); err != nil {
		return session, err
	}
	done(stdout, "Signed in to %s", cloudName)
	return session, nil
}

func openBrowser(address string) {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	command := exec.Command(opener, address)
	if command.Start() == nil {
		go func() { _ = command.Wait() }()
	}
}

type cloudWorkspace struct {
	Mail          string     `json:"mail"`
	Status        string     `json:"status"`
	Plan          string     `json:"plan"`
	TrialEnds     *time.Time `json:"trial_ends,omitempty"`
	PaidUntil     *time.Time `json:"paid_until,omitempty"`
	TrialDaysLeft int        `json:"trial_days_left,omitempty"`
	Billing       string     `json:"billing"`
	Storage       int64      `json:"storage"`
	StorageLimit  int64      `json:"storage_limit"`
}

func trialDaysLeft(space cloudWorkspace, now time.Time) int {
	if space.Status == "paid" || space.TrialEnds == nil || !space.TrialEnds.After(now) {
		return 0
	}
	return int((space.TrialEnds.Sub(now) + 24*time.Hour - 1) / (24 * time.Hour))
}

func cloudConnect(ctx context.Context, server string, stdin io.Reader, stdout io.Writer) error {
	var watcher daemon.Watcher
	if _, err := cloudCall(ctx, stdin, stdout, http.MethodPost, "/api/cloud/servers", map[string]string{"name": server}, &watcher); err != nil {
		return err
	}
	if err := sendJSON(ctx, server, watcher, "watchers", "connect"); err != nil {
		return fmt.Errorf("%s waits for %s, but the server did not take the watcher: %w. Run it again", cloudName, server, err)
	}
	done(stdout, "%s reports to %s every minute", server, cloudName)
	hint(stdout, "See it with", build.Name+" watcher")
	return nil
}

func cloudDisconnect(ctx context.Context, server string, yes bool, stdin io.Reader, stdout io.Writer) error {
	question := fmt.Sprintf("Stop watching %s in %s? Nobody gets a mail when it goes silent.", server, cloudName)
	if err := confirm(ctx, yes, question); err != nil {
		return err
	}
	status, err := cloudCall(ctx, stdin, stdout, http.MethodDelete, "/api/cloud/servers/"+url.PathEscape(server), nil, nil)
	if err != nil && status != http.StatusNotFound {
		return err
	}
	if err := sshRun(ctx, server, hereLine("watchers", "disconnect", cloudURL()), nil, io.Discard, os.Stderr); err != nil {
		return fmt.Errorf("%s no longer watches %s, but the server still has it as a watcher, its reports get no answer: %w", cloudName, server, err)
	}
	done(stdout, "%s no longer reports to %s", server, cloudName)
	return nil
}

func cloudLogout(ctx context.Context, stdout io.Writer) error {
	session, err := loadCloudSession()
	if errors.Is(err, errNotSignedIn) {
		fmt.Fprintln(stdout, "This laptop is not signed in to "+cloudName+".")
		return nil
	}
	if err != nil {
		return err
	}
	_, ended := session.call(ctx, http.MethodPost, "/api/cli/logout", nil, nil)
	file, err := cloudSessionFile()
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil {
		return err
	}
	done(stdout, "This laptop is signed out of %s. Your servers keep reporting", cloudName)
	if ended != nil && !errors.Is(ended, errSessionEnded) {
		fmt.Fprintln(stdout, terminal.Warn(ended.Error()))
		hint(stdout, "Sign the session out there on", session.URL+"/cloud/settings")
	}
	return nil
}
