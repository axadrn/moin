package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/protocol"
)

type pgTarget struct {
	container string
	user      string
	database  string
}

func (a *apps) postgres(ctx context.Context, app string, database protocol.Database) (pgTarget, error) {
	container, err := a.serviceContainer(ctx, app, database.Service, "Postgres")
	if err != nil {
		return pgTarget{}, err
	}
	envJSON, err := a.output(ctx, "docker", "inspect", "-f", "{{json .Config.Env}}", container)
	if err != nil {
		return pgTarget{}, err
	}
	var env []string
	_ = json.Unmarshal([]byte(envJSON), &env)
	user, name := pgNames(env)
	return pgTarget{container: container, user: user, database: name}, nil
}

func pgNames(env []string) (user, database string) {
	for _, item := range env {
		key, value, _ := strings.Cut(item, "=")
		switch key {
		case "POSTGRES_USER":
			user = value
		case "POSTGRES_DB":
			database = value
		}
	}
	if user == "" {
		user = "postgres"
	}
	if database == "" {
		database = user
	}
	return user, database
}

var servicePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func validService(name string) bool { return len(name) <= 63 && servicePattern.MatchString(name) }

func (t pgTarget) exec(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	command := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", t.container}, args...)...)
	var stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, &stderr
	err := command.Run()
	if err != nil {
		slog.Error("postgres: a command failed", "command", args[0], "stderr", stderr.String())
		if message := pgError(stderr.String()); message != "" {
			return errors.New(message)
		}
		return err
	}
	return nil
}

var (
	pgPrivate = []string{"CONTEXT:", "DETAIL:", "Command was:"}
	pgMessage = []string{"pg_restore:", "pg_dump:", "psql:", "ERROR:", "FATAL:", "HINT:", "WARNING:", "NOTICE:"}
)

func pgError(stderr string) string {
	var lines []string
	private := false
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case startsWith(line, pgPrivate):
			private = true
		case startsWith(line, pgMessage):
			private = false
		}
		if private || line == "" || line == "^" || strings.HasPrefix(line, "LINE ") {
			continue
		}
		lines = append(lines, cleanPsqlLine(line))
	}
	return strings.Join(lines, "; ")
}

func cleanPsqlLine(line string) string {
	if !strings.HasPrefix(line, "psql:") {
		return line
	}
	if _, rest, ok := strings.Cut(line, ": ERROR:"); ok {
		return "ERROR:" + rest
	}
	if parts := strings.SplitN(line, ": ", 3); len(parts) == 3 {
		return parts[2]
	}
	return line
}

func startsWith(line string, starts []string) bool {
	return slices.ContainsFunc(starts, func(start string) bool { return strings.HasPrefix(line, start) })
}

func (t pgTarget) psql(ctx context.Context, script string, vars map[string]string, tags bool) (string, error) {
	args := []string{"psql", "-X", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-h", pgSocket, "-U", t.user, "-d", t.database}
	if !tags {
		args = append(args, "-q")
	}
	for name, value := range vars {
		args = append(args, "-v", name+"="+value)
	}
	var stdout bytes.Buffer
	err := t.exec(ctx, strings.NewReader(script), &stdout, args...)
	return stdout.String(), err
}

func (t pgTarget) answers(ctx context.Context) bool {
	return exec.CommandContext(ctx, "docker", "exec", t.container, "pg_isready", "-q", "-h", "127.0.0.1").Run() == nil
}

const pgSocket = "/var/run/postgresql"
