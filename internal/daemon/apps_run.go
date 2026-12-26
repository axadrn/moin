package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (a *apps) composeArgs(app, composeJSON string, args ...string) []string {
	base := []string{"compose", "-p", app, "-f", composeJSON}
	base = append(base, a.envArgs(app, filepath.Dir(composeJSON))...)
	return append(base, args...)
}

func (a *apps) compose(ctx context.Context, app, composeJSON string, logf func(string, ...any), args ...string) error {
	return a.run(ctx, logf, nil, a.composeArgs(app, composeJSON, append([]string{"--progress", "plain"}, args...)...)...)
}

func (a *apps) run(ctx context.Context, logf func(string, ...any), environment []string, args ...string) error {
	command := exec.CommandContext(ctx, "docker", args...)
	if environment != nil {
		command.Env = append(os.Environ(), environment...)
	}
	reader, writer := io.Pipe()
	command.Stdout, command.Stderr = writer, writer
	lastCh := make(chan string, 1)
	go func() { lastCh <- streamCommandOutput(reader, logf) }()
	err := command.Run()
	writer.Close()
	last := <-lastCh
	if err != nil && last != "" && ctx.Err() == nil {
		return fmt.Errorf("%s: %w", last, err)
	}
	return err
}

func streamCommandOutput(reader io.Reader, logf func(string, ...any)) string {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	last := ""
	for scanner.Scan() {
		logf("%s", scanner.Text())
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			last = line
		}
	}
	return last
}

func (a *apps) output(ctx context.Context, name string, args ...string) (string, error) {
	return a.outputEnv(ctx, nil, name, args...)
}

func (a *apps) outputEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	command := exec.CommandContext(ctx, name, args...)
	if env != nil {
		command.Env = append(os.Environ(), env...)
	}
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if err != nil {
		message := lastLine(stderr.String())
		if message == "" {
			return "", err
		}
		return "", errors.New(message)
	}
	return stdout.String(), nil
}

func (a *apps) stopOnly(ctx context.Context, app string, services ...string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	return a.compose(ctx, app, a.composeJSON(app), func(string, ...any) {}, append([]string{"stop"}, services...)...)
}

func (a *apps) projectContainers(ctx context.Context, app, service, status string) ([]string, error) {
	args := []string{"ps", "-aq",
		"--filter", "label=com.docker.compose.project=" + app,
		"--filter", "label=com.docker.compose.oneoff=False",
	}
	if service != "" {
		args = append(args, "--filter", "label=com.docker.compose.service="+service)
	}
	if status != "" {
		args = append(args, "--filter", "status="+status)
	}
	out, err := a.output(ctx, "docker", args...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

func (a *apps) runningContainerIDs(ctx context.Context, app string, services ...string) ([]string, error) {
	if len(services) == 0 {
		return a.projectContainers(ctx, app, "", "running")
	}
	ids := []string{}
	for _, service := range services {
		found, err := a.projectContainers(ctx, app, service, "running")
		if err != nil {
			return nil, err
		}
		ids = append(ids, found...)
	}
	return ids, nil
}

func (a *apps) expectedContainerIDs(ctx context.Context, app, composeJSON string) ([]string, error) {
	services, ok := longRunningServices(composeJSON)
	if !ok {
		return a.projectContainers(ctx, app, "", "")
	}
	if len(services) == 0 {
		return nil, nil
	}
	ids := []string{}
	for _, service := range services {
		found, err := a.projectContainers(ctx, app, service, "")
		if err != nil {
			return nil, err
		}
		ids = append(ids, found...)
	}
	return ids, nil
}

func longRunningServices(composeJSON string) ([]string, bool) {
	var config struct {
		Services map[string]struct {
			Restart string `json:"restart"`
			Deploy  struct {
				RestartPolicy struct {
					Condition string `json:"condition"`
				} `json:"restart_policy"`
			} `json:"deploy"`
		} `json:"services"`
	}
	body, err := os.ReadFile(composeJSON)
	if err != nil {
		return nil, false
	}
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, false
	}
	services := make([]string, 0, len(config.Services))
	for name, service := range config.Services {
		if isOneShotRestart(service.Restart, service.Deploy.RestartPolicy.Condition) {
			continue
		}
		services = append(services, name)
	}
	slices.Sort(services)
	return services, true
}

func isOneShotRestart(restart, condition string) bool {
	if cond := strings.ToLower(strings.TrimSpace(condition)); cond != "" {
		return cond == "none" || cond == "no" || cond == "on-failure"
	}
	policy := strings.ToLower(strings.TrimSpace(restart))
	return policy == "no" || policy == "on-failure" || strings.HasPrefix(policy, "on-failure:")
}

func (a *apps) containerRunning(ctx context.Context, id string) (bool, error) {
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Running}}", id)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "true", nil
}

func (a *apps) ensureContainerRunning(ctx context.Context, app, id string) error {
	running, err := a.containerRunning(ctx, id)
	if err != nil {
		return fmt.Errorf("check %s container %s: %w", app, id, err)
	}
	if running {
		return nil
	}
	if _, err := a.output(ctx, "docker", "start", id); err != nil {
		return fmt.Errorf("start %s container %s: %w", app, id, err)
	}
	running, err = a.containerRunning(ctx, id)
	if err != nil {
		return fmt.Errorf("check %s container %s: %w", app, id, err)
	}
	if !running {
		return fmt.Errorf("%s container %s stayed down after start", app, id)
	}
	return nil
}

func (a *apps) ensureContainersRunning(ctx context.Context, app string, ids []string) error {
	var errs []error
	for _, id := range ids {
		if err := a.ensureContainerRunning(ctx, app, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *apps) stopServices(ctx context.Context, app string, services ...string) (start func() error, err error) {
	ctx = context.WithoutCancel(ctx)
	if a.stoppedOnPurpose(app) {
		if err := a.stopOnly(ctx, app, services...); err != nil {
			return nil, fmt.Errorf("stop the app: %w; nothing changed", err)
		}
		return func() error { return nil }, nil
	}
	runningIDs, err := a.runningContainerIDs(ctx, app, services...)
	if err != nil {
		return nil, fmt.Errorf("list running containers of %s: %w; nothing changed", app, err)
	}
	start = func() error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := a.compose(ctx, app, a.composeJSON(app), func(string, ...any) {}, append([]string{"start"}, services...)...); err != nil {
			return err
		}
		return a.ensureContainersRunning(ctx, app, runningIDs)
	}
	if err := a.stopOnly(ctx, app, services...); err != nil {
		return nil, errors.Join(fmt.Errorf("stop the app: %w; nothing changed", err), start())
	}
	return start, nil
}
