package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type mongoEngine struct {
	overLive
}

func newMongoEngine(b *backups, app string, database protocol.Database) *mongoEngine {
	e := &mongoEngine{}
	e.overLive = overLive{b: b, app: app, database: database, db: e, ending: ".archive.gz"}
	return e
}

type mongoTarget struct {
	container string
}

const mongoTool = `user="$MONGO_INITDB_ROOT_USERNAME"
password="$MONGO_INITDB_ROOT_PASSWORD"
if [ -f "$MONGO_INITDB_ROOT_USERNAME_FILE" ]; then user=$(cat "$MONGO_INITDB_ROOT_USERNAME_FILE"); fi
if [ -f "$MONGO_INITDB_ROOT_PASSWORD_FILE" ]; then password=$(cat "$MONGO_INITDB_ROOT_PASSWORD_FILE"); fi
tool=$1
shift
if [ -z "$user" ]; then exec "$tool" "$@"; fi
umask 077
file=$(mktemp)
trap 'rm -f "$file"' EXIT
printf "password: '%s'\n" "$(printf %s "$password" | sed "s/'/''/g")" > "$file"
"$tool" --config "$file" --username "$user" --authenticationDatabase admin "$@"`

const mongoLogin = `const read = (name) => process.env[name + "_FILE"] ? require("fs").readFileSync(process.env[name + "_FILE"], "utf8").trim() : process.env[name];
if (read("MONGO_INITDB_ROOT_USERNAME")) db.getSiblingDB("admin").auth(read("MONGO_INITDB_ROOT_USERNAME"), read("MONGO_INITDB_ROOT_PASSWORD"));
const own = ["admin", "config", "local"];
const databases = () => db.adminCommand({listDatabases: 1}).databases.filter((d) => !own.includes(d.name));
`

var mongoOwn = []string{"--nsExclude", "admin.*", "--nsExclude", "config.*"}

func (e *mongoEngine) target(ctx context.Context) (mongoTarget, error) {
	container, err := e.b.apps.serviceContainer(ctx, e.app, e.database.Service, "MongoDB")
	return mongoTarget{container: container}, err
}

func (t mongoTarget) tool(ctx context.Context, stdin io.Reader, stdout io.Writer, tool string, args ...string) error {
	run := append([]string{"exec", "-i", t.container, "sh", "-c", mongoTool, "sh", tool, "--quiet"}, args...)
	command := exec.CommandContext(ctx, "docker", run...)
	var stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, &stderr
	if err := command.Run(); err != nil {
		slog.Error("mongo: a command failed", "command", tool, "stderr", stderr.String())
		return mongoError(tool, stderr.String(), err)
	}
	return nil
}

func (t mongoTarget) js(ctx context.Context, script string) (string, error) {
	command := exec.CommandContext(ctx, "docker", "exec", t.container, "mongosh", "--quiet", "--norc", "--eval", mongoLogin+script)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		slog.Error("mongo: a script failed", "stderr", stderr.String())
		return "", mongoError("mongosh", stderr.String(), err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (t mongoTarget) answers(ctx context.Context) bool {
	return exec.CommandContext(ctx, "docker", "exec", t.container, "mongosh", "--quiet", "--norc", "--eval", mongoLogin+`db.runCommand({ping: 1})`).Run() == nil
}

func (t mongoTarget) takesWrites(ctx context.Context) bool {
	return exec.CommandContext(ctx, "docker", "exec", t.container, "mongosh", "--quiet", "--norc", "--eval", mongoLogin+`const hello = db.hello();
if (hello.isreplicaset) {
	const { replication, net } = db.serverCmdLineOpts().parsed;
	rs.initiate({_id: replication.replSetName ?? replication.replSet, members: [{_id: 0, host: "127.0.0.1:" + (net?.port ?? 27017)}]});
}
if (!hello.isWritablePrimary) quit(1);`).Run() == nil
}

func mongoError(tool, stderr string, err error) error {
	if strings.Contains(stderr, "AuthenticationFailed") || strings.Contains(stderr, "Authentication failed") {
		return errors.New("MongoDB did not let " + build.Name + " in: " + build.Name + " logs in with the MONGO_INITDB_ROOT_USERNAME and MONGO_INITDB_ROOT_PASSWORD of the service")
	}
	for _, line := range strings.Split(stderr, "\n") {
		for _, start := range []string{"Failed: ", "MongoServerError: "} {
			if _, message, ok := strings.Cut(line, start); ok {
				if end := strings.IndexAny(message, ":;({["); end >= 0 {
					message = message[:end]
				}
				return fmt.Errorf("%s: %s", tool, strings.TrimSpace(message))
			}
		}
	}
	return fmt.Errorf("%s: %w", tool, err)
}

func (e *mongoEngine) Backup(ctx context.Context, w io.Writer) error { return e.dump(ctx, w) }

func (e *mongoEngine) dump(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	return t.tool(ctx, nil, w, "mongodump", "--archive", "--gzip")
}

func (t mongoTarget) load(ctx context.Context, archive io.Reader) error {
	return t.tool(ctx, archive, io.Discard, "mongorestore", append([]string{"--archive", "--gzip"}, mongoOwn...)...)
}

func (e *mongoEngine) replace(ctx context.Context, archive io.Reader) error {
	t, err := e.target(ctx)
	if err == nil {
		err = waitFor(ctx, t.container, t.answers)
	}
	if err != nil {
		return err
	}
	if _, err := t.js(ctx, `for (const d of databases()) db.getSiblingDB(d.name).dropDatabase();`); err != nil {
		return err
	}
	return t.load(ctx, archive)
}

func (e *mongoEngine) Size(ctx context.Context) (int64, error) {
	t, err := e.target(ctx)
	if err != nil {
		return 0, err
	}
	out, err := t.js(ctx, `print(databases().reduce((sum, d) => sum + Number(d.sizeOnDisk), 0));`)
	if err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	var size int64
	if _, err := fmt.Sscan(out, &size); err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	return size, nil
}

func (e *mongoEngine) Check(ctx context.Context, from source) error {
	t, err := e.target(ctx)
	if err == nil {
		err = e.b.apps.roomForCheck(ctx, from.size)
	}
	if err != nil {
		return notChecked{err}
	}
	name, remove := e.b.apps.throwawayContainer(ctx, "check", e.app, e.database.Service)
	defer remove()
	check := mongoTarget{container: name}
	if err := e.b.apps.mirror(ctx, t.container, name, nil, check.takesWrites); err != nil {
		return notChecked{fmt.Errorf("start a MongoDB for the check: %w", err)}
	}
	if err := check.load(ctx, from.backup); err != nil {
		return err
	}
	_, err = check.js(ctx, mongoRead)
	return err
}

const mongoRead = `for (const d of databases()) {
	const database = db.getSiblingDB(d.name);
	for (const collection of database.getCollectionInfos({type: "collection"})) {
		database.getCollection(collection.name).find().itcount();
		if (!database.runCommand({validate: collection.name}).valid) throw new Error("a collection of the backup does not read");
	}
}`
