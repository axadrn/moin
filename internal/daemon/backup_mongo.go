package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"slices"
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
trap 'rm -f "$file"' EXIT INT TERM HUP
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

func (t mongoTarget) writable(ctx context.Context) bool {
	return exec.CommandContext(ctx, "docker", "exec", t.container, "mongosh", "--quiet", "--norc", "--eval", mongoLogin+`if (!db.hello().isWritablePrimary) quit(1);`).Run() == nil
}

func (t mongoTarget) takesWrites(ctx context.Context) bool {
	if !entrypointDone(ctx, t.container) {
		return false
	}
	return exec.CommandContext(ctx, "docker", "exec", t.container, "mongosh", "--quiet", "--norc", "--eval", mongoLogin+`const hello = db.hello();
if (hello.isreplicaset) {
	const { replication, net } = db.serverCmdLineOpts().parsed;
	rs.initiate({_id: replication.replSetName ?? replication.replSet, members: [{_id: 0, host: "127.0.0.1:" + (net?.port ?? 27017)}]});
}
if (!hello.isWritablePrimary) quit(1);`).Run() == nil
}

func (t mongoTarget) hasOplog(ctx context.Context) (bool, error) {
	out, err := t.js(ctx, `print(Boolean(db.hello().setName) && db.getSiblingDB("local").getCollectionInfos({name: "oplog.rs"}).length > 0);`)
	if err != nil {
		return false, err
	}
	return out == "true", nil
}

func mongoError(tool, stderr string, err error) error {
	if strings.Contains(stderr, "AuthenticationFailed") || strings.Contains(stderr, "Authentication failed") {
		return errors.New("MongoDB did not let " + build.Name + " in: " + build.Name + " logs in with the MONGO_INITDB_ROOT_USERNAME and MONGO_INITDB_ROOT_PASSWORD of the service")
	}
	for _, line := range strings.Split(stderr, "\n") {
		if message, ok := mongoErrorMessage(line); ok {
			return fmt.Errorf("%s: %s", tool, message)
		}
	}
	return fmt.Errorf("%s: %w", tool, err)
}

func mongoErrorMessage(line string) (string, bool) {
	for _, start := range []string{"Failed: ", "MongoServerError: "} {
		_, message, ok := strings.Cut(line, start)
		if !ok {
			continue
		}
		if end := strings.IndexAny(message, ":;({["); end >= 0 {
			message = message[:end]
		}
		return strings.TrimSpace(message), true
	}
	return "", false
}

func (e *mongoEngine) dump(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	oplog, err := t.hasOplog(ctx)
	if err != nil {
		return err
	}
	args := []string{"--archive", "--gzip"}
	if oplog {
		args = append(args, "--oplog")
	}
	return t.tool(ctx, nil, w, "mongodump", args...)
}

func (t mongoTarget) load(ctx context.Context, archive io.Reader) error {
	hasOplog, archive := mongoArchiveHasOplog(archive)
	args := []string{"--archive", "--gzip"}
	if hasOplog {
		args = append(args, "--oplogReplay")
	} else {
		args = append(args, mongoOwn...)
	}
	return t.tool(ctx, archive, io.Discard, "mongorestore", args...)
}

func mongoArchiveHasOplog(archive io.Reader) (bool, io.Reader) {
	var seen bytes.Buffer
	has := readMongoArchiveOplog(io.TeeReader(io.LimitReader(archive, 16<<20), &seen))
	return has, io.MultiReader(&seen, archive)
}

func readMongoArchiveOplog(r io.Reader) bool {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return false
	}
	defer gz.Close()
	lr := io.LimitReader(gz, 16<<20)
	var head [4]byte
	if _, err := io.ReadFull(lr, head[:]); err != nil {
		return false
	}
	if binary.LittleEndian.Uint32(head[:]) != 0x8199e26d {
		return false
	}
	if _, ok := readMongoBSON(lr); !ok {
		return false
	}
	for {
		doc, ok := readMongoBSON(lr)
		if !ok {
			return false
		}
		if mongoPreludeIsOplog(doc) {
			return true
		}
	}
}

func readMongoBSON(r io.Reader) ([]byte, bool) {
	var raw [4]byte
	if _, err := io.ReadFull(r, raw[:]); err != nil {
		return nil, false
	}
	size := int32(binary.LittleEndian.Uint32(raw[:]))
	if size < 5 || size > 16<<20 {
		return nil, false
	}
	body := make([]byte, size-4)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, false
	}
	if body[len(body)-1] != 0 {
		return nil, false
	}
	return body[:len(body)-1], true
}

func mongoPreludeIsOplog(body []byte) bool {
	var db, collection string
	for len(body) > 0 {
		kind := body[0]
		body = body[1:]
		end := bytes.IndexByte(body, 0)
		if end < 0 {
			return false
		}
		key := string(body[:end])
		body = body[end+1:]
		var val string
		var ok bool
		val, body, ok = skipMongoBSONValue(kind, body)
		if !ok {
			return false
		}
		switch key {
		case "db":
			db = val
		case "collection":
			collection = val
		}
	}
	return db == "" && (collection == "oplog" || collection == "oplog.bson")
}

func skipMongoBSONValue(kind byte, b []byte) (string, []byte, bool) {
	switch kind {
	case 0x06, 0x0a, 0x7f, 0xff:
		return "", b, true
	case 0x08:
		return skipBSONFixed(b, 1)
	case 0x10:
		return skipBSONFixed(b, 4)
	case 0x01, 0x09, 0x11, 0x12:
		return skipBSONFixed(b, 8)
	case 0x07:
		return skipBSONFixed(b, 12)
	case 0x13:
		return skipBSONFixed(b, 16)
	case 0x02, 0x0d, 0x0e:
		return skipBSONString(kind, b)
	case 0x03, 0x04, 0x0f:
		return skipBSONSized(b, 5, 0)
	case 0x05:
		return skipBSONSized(b, 0, 5)
	case 0x0b:
		return skipBSONRegex(b)
	case 0x0c:
		return skipBSONSized(b, 1, 16)
	default:
		return "", nil, false
	}
}

func skipBSONFixed(b []byte, size int) (string, []byte, bool) {
	if len(b) < size {
		return "", nil, false
	}
	return "", b[size:], true
}

func skipBSONString(kind byte, b []byte) (string, []byte, bool) {
	if len(b) < 4 {
		return "", nil, false
	}
	n := int32(binary.LittleEndian.Uint32(b[:4]))
	if n < 1 || int(n) > len(b)-4 {
		return "", nil, false
	}
	val := ""
	if kind == 0x02 {
		val = string(b[4 : 4+n-1])
	}
	return val, b[4+n:], true
}

func skipBSONSized(b []byte, minLen, overhead int) (string, []byte, bool) {
	if len(b) < max(4, overhead) {
		return "", nil, false
	}
	n := int32(binary.LittleEndian.Uint32(b[:4]))
	if n < int32(minLen) || int(n) > len(b)-overhead {
		return "", nil, false
	}
	return "", b[overhead+int(n):], true
}

func skipBSONRegex(b []byte) (string, []byte, bool) {
	for range 2 {
		end := bytes.IndexByte(b, 0)
		if end < 0 {
			return "", nil, false
		}
		b = b[end+1:]
	}
	return "", b, true
}

func (e *mongoEngine) replace(ctx context.Context, archive io.Reader) error {
	t, err := e.target(ctx)
	if err == nil {
		err = waitFor(ctx, t.container, t.writable)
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

func stripMongoAuthArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--auth":
			continue
		case arg == "--keyFile":
			i++
			continue
		case strings.HasPrefix(arg, "--keyFile="):
			continue
		}
		out = append(out, arg)
	}
	return out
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
	stripAuth := func(c *inspected) {
		if len(c.Config.Entrypoint) > 0 {
			rest := stripMongoAuthArgs(slices.Concat(c.Config.Entrypoint[1:], c.Config.Cmd))
			c.Config.Entrypoint = c.Config.Entrypoint[:1]
			c.Config.Cmd = rest
			return
		}
		c.Config.Cmd = stripMongoAuthArgs(c.Config.Cmd)
	}
	if err := e.b.apps.mirrorWith(ctx, t.container, name, nil, check.takesWrites, stripAuth); err != nil {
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
