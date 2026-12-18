package daemon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (a *apps) composeArgs(app, composeJSON string, args ...string) []string {
	base := []string{"compose", "-p", a.projectOf(app), "-f", composeJSON}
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
	lines := make(chan struct{})
	last := ""
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			logf("%s", scanner.Text())
			if line := strings.TrimSpace(scanner.Text()); line != "" {
				last = line
			}
		}
	}()
	err := command.Run()
	writer.Close()
	<-lines
	if err != nil && last != "" && ctx.Err() == nil {
		return fmt.Errorf("%s: %w", last, err)
	}
	return err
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

func (a *apps) stopServices(ctx context.Context, app string, services ...string) (start func() error, err error) {
	ctx = context.WithoutCancel(ctx)
	run := func(args ...string) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return a.compose(ctx, app, a.composeJSON(app), func(string, ...any) {}, append(args, services...)...)
	}
	start = func() error { return run("start") }
	if err := run("stop"); err != nil {
		return nil, errors.Join(fmt.Errorf("stop the app: %w; nothing changed", err), start())
	}
	return start, nil
}
