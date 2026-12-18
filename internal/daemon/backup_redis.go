package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type redisEngine struct {
	overLive
}

func newRedisEngine(b *backups, app string, database protocol.Database) *redisEngine {
	e := &redisEngine{}
	e.overLive = overLive{b: b, app: app, database: database, db: e, ending: ".rdb.gz"}
	return e
}

type redisTarget struct {
	container string
	image     string
	password  string
	port      string
}

const redisSidePort = "16399"

func (e *redisEngine) target(ctx context.Context) (redisTarget, error) {
	a := e.b.apps
	container, err := a.serviceContainer(ctx, e.app, e.database.Service, "Redis")
	if err != nil {
		return redisTarget{}, err
	}
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{.Image}} {{json .Args}}", container)
	if err != nil {
		return redisTarget{}, err
	}
	image, argsJSON, _ := strings.Cut(strings.TrimSpace(out), " ")
	var args []string
	_ = json.Unmarshal([]byte(argsJSON), &args)
	return redisTarget{container: container, image: image, password: redisArg(args, "--requirepass"), port: redisArg(args, "--port")}, nil
}

func redisArg(args []string, name string) string {
	for i, arg := range args[:max(len(args)-1, 0)] {
		if arg == name {
			return args[i+1]
		}
	}
	return ""
}

func (t redisTarget) command(ctx context.Context, args ...string) *exec.Cmd {
	run := []string{"exec", "-i"}
	if t.password != "" {
		run = append(run, "-e", "REDISCLI_AUTH")
	}
	run = append(run, t.container, "redis-cli", "-e")
	if t.port != "" {
		run = append(run, "-p", t.port)
	}
	command := exec.CommandContext(ctx, "docker", append(run, args...)...)
	command.Env = append(os.Environ(), "REDISCLI_AUTH="+t.password)
	return command
}

func (t redisTarget) cli(ctx context.Context, stdout io.Writer, args ...string) error {
	command := t.command(ctx, args...)
	var stderr bytes.Buffer
	command.Stdout, command.Stderr = stdout, &stderr
	if err := command.Run(); err != nil {
		slog.Error("redis: a command failed", "command", args[0], "stderr", stderr.String())
		return redisError(stderr.String(), err)
	}
	return nil
}

func (t redisTarget) ask(ctx context.Context, args ...string) (string, error) {
	var stdout bytes.Buffer
	err := t.cli(ctx, &stdout, args...)
	return strings.TrimSpace(stdout.String()), err
}

func (t redisTarget) answers(ctx context.Context) bool {
	out, err := t.command(ctx, "PING").Output()
	return err == nil && strings.TrimSpace(string(out)) == "PONG"
}

func redisError(stderr string, err error) error {
	if strings.Contains(stderr, "NOAUTH") || strings.Contains(stderr, "WRONGPASS") {
		return errors.New("Redis did not let " + build.Name + " in: " + build.Name + " reads the password from --requirepass in the command of the service, or from REDISCLI_AUTH in its environment")
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return errors.New("redis-cli: " + last)
	}
	return fmt.Errorf("redis-cli: %w", err)
}

func (e *redisEngine) Copy(ctx context.Context, w io.Writer) error { return e.dump(ctx, w) }

func (e *redisEngine) dump(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	file := "/data/" + tempName(strings.ToLower(rand.Text())+".rdb")
	defer exec.CommandContext(context.WithoutCancel(ctx), "docker", "exec", t.container, "rm", "-f", file).Run()
	if err := t.cli(ctx, io.Discard, "--rdb", file); err != nil {
		return err
	}
	zipped := gzip.NewWriter(w)
	read := exec.CommandContext(ctx, "docker", "exec", t.container, "cat", file)
	read.Stdout = zipped
	if err := read.Run(); err != nil {
		return fmt.Errorf("read the dump out of the Redis container: %w", err)
	}
	return zipped.Close()
}

func (e *redisEngine) Size(ctx context.Context) (int64, error) {
	t, err := e.target(ctx)
	if err != nil {
		return 0, err
	}
	info, err := t.ask(ctx, "INFO", "memory")
	if err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	var size int64
	for _, line := range strings.Split(info, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "used_memory:"); ok {
			_, err = fmt.Sscan(value, &size)
		}
	}
	if err != nil || size == 0 {
		return 0, errors.New("see how big the database is: Redis did not say")
	}
	return size, nil
}

func (e *redisEngine) second(ctx context.Context, t redisTarget) (second redisTarget, remove func(), err error) {
	name, remove := e.b.apps.throwawayContainer(ctx, "restore", e.app, e.database.Service)
	remove()
	_, err = e.b.apps.output(ctx, "docker", "run", "-d", "--name", name, "--network", "container:"+t.container, "--entrypoint", "sleep", t.image, "86400")
	if err != nil {
		remove()
		return redisTarget{}, nil, err
	}
	return redisTarget{container: name, image: t.image, port: redisSidePort}, remove, nil
}

func redisExec(ctx context.Context, stdin io.Reader, args ...string) error {
	command := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i"}, args...)...)
	command.Stdin = stdin
	out, err := command.CombinedOutput()
	if err != nil {
		slog.Error("redis: a command failed", "command", args, "output", string(out))
	}
	return err
}

func (t redisTarget) put(ctx context.Context, dump io.Reader) error {
	unzipped, err := gzip.NewReader(dump)
	if err != nil {
		return fmt.Errorf("the copy is not gzipped: %w", err)
	}
	if err := redisExec(ctx, unzipped, t.container, "sh", "-c", "cat > /data/dump.rdb"); err != nil {
		return fmt.Errorf("write the dump: %w", err)
	}
	return nil
}

func (t redisTarget) serve(ctx context.Context, dump io.Reader) error {
	if err := t.put(ctx, dump); err != nil {
		return err
	}
	if err := redisExec(ctx, nil, t.container, "redis-check-rdb", "/data/dump.rdb"); err != nil {
		return errors.New("the copy is not a dump Redis reads")
	}
	if err := redisExec(ctx, nil, "-d", t.container, "redis-server", "--port", t.port, "--bind", "127.0.0.1", "--dir", "/data", "--save", "", "--appendonly", "no"); err != nil {
		return fmt.Errorf("start a Redis with the dump: %w", err)
	}
	if err := waitFor(ctx, t.container, t.answers); err != nil {
		return fmt.Errorf("the Redis with the dump: %w", err)
	}
	return nil
}

func (e *redisEngine) Check(ctx context.Context, from source) error {
	t, err := e.target(ctx)
	if err == nil {
		err = e.b.apps.roomForCheck(ctx, from.size)
	}
	if err != nil {
		return notChecked{err}
	}
	name, remove := e.b.apps.throwawayContainer(ctx, "check", e.app, e.database.Service)
	defer remove()
	check := redisTarget{container: name, password: t.password, port: t.port}
	err = e.b.apps.mirror(ctx, t.container, name, nil, check.answers, "--dir", "/data", "--dbfilename", "dump.rdb", "--appendonly", "no")
	if err != nil {
		return notChecked{fmt.Errorf("start a Redis for the check: %w", err)}
	}
	if err := check.put(ctx, from.copy); err != nil {
		return err
	}
	_, err = e.b.apps.output(ctx, "docker", "kill", name)
	if err == nil {
		_, err = e.b.apps.output(ctx, "docker", "start", name)
	}
	if err != nil {
		return notChecked{fmt.Errorf("start the Redis for the check again: %w", err)}
	}
	if err := waitFor(ctx, name, check.answers); err != nil {
		return fmt.Errorf("the Redis with the dump: %w", err)
	}
	_, err = check.ask(ctx, "DBSIZE")
	return err
}

func (e *redisEngine) replace(ctx context.Context, dump io.Reader) error {
	t, err := e.target(ctx)
	if err == nil {
		err = waitFor(ctx, t.container, t.answers)
	}
	if err != nil {
		return err
	}
	second, remove, err := e.second(ctx, t)
	if err != nil {
		return fmt.Errorf("start a container for the restore: %w", err)
	}
	defer remove()
	if err := second.serve(ctx, dump); err != nil {
		return err
	}
	_, err = t.ask(ctx, "REPLICAOF", "127.0.0.1", redisSidePort)
	if err == nil {
		err = t.followed(ctx)
	}
	_, alone := t.ask(ctx, "REPLICAOF", "NO", "ONE")
	return errors.Join(err, alone)
}

func (t redisTarget) followed(ctx context.Context) error {
	for waited := 0; ; waited++ {
		info, err := t.ask(ctx, "INFO", "replication")
		if err != nil {
			return err
		}
		if strings.Contains(info, "master_link_status:up") {
			return nil
		}
		if waited >= 90 && !strings.Contains(info, "master_sync_in_progress:1") {
			return errors.New("the Redis did not take the data in three minutes")
		}
		time.Sleep(2 * time.Second)
	}
}
