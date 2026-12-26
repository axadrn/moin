package daemon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func TestMongoError(t *testing.T) {
	for _, test := range []struct{ stderr, want string }{
		{"2026-11-28T14:50:29.680+0000\tFailed: stream or file does not appear to be a mongodump archive\n", "mongorestore: stream or file does not appear to be a mongodump archive"},
		{"2026-11-28T14:50:29.813+0000\tFailed: corruption found in archive; ParserConsumer.BodyBSON() ( corruption found in archive; read bson ( unexpected EOF ) )\n", "mongorestore: corruption found in archive"},
		{"2026-11-28T14:50:29.813+0000\tFailed: shop.users: error restoring from archive on stdin: E11000 duplicate key error collection: shop.users index: email_1 dup key: { email: \"ada@example.com\" }\n", "mongorestore: shop.users"},
		{"Failed: can't create session: failed to connect: connection() error occurred during connection handshake: auth error: sasl conversation error: unable to authenticate using mechanism \"SCRAM-SHA-256\": (AuthenticationFailed) Authentication failed.\n", "MongoDB did not let moin in: moin logs in with the MONGO_INITDB_ROOT_USERNAME and MONGO_INITDB_ROOT_PASSWORD of the service"},
		{"sh: 1: mongorestore: not found\n", "mongorestore: exit status 127"},
	} {
		if got := mongoError("mongorestore", test.stderr, errors.New("exit status 127")).Error(); got != test.want {
			t.Errorf("mongoError(%q) = %q, want %q", test.stderr, got, test.want)
		}
	}
}

func TestStripMongoAuthArgs(t *testing.T) {
	in := []string{"--replSet", "rs0", "--auth", "--keyFile", "/etc/key", "--keyFile=/etc/other", "--bind_ip_all"}
	want := []string{"--replSet", "rs0", "--bind_ip_all"}
	if got := stripMongoAuthArgs(in); !slices.Equal(got, want) {
		t.Fatalf("stripMongoAuthArgs = %v, want %v", got, want)
	}
}

func TestMongoPreludeIsOplog(t *testing.T) {
	bsonString := func(key, val string) []byte {
		out := append([]byte{0x02}, append([]byte(key), 0)...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(val)+1))
		return append(append(out, val...), 0)
	}
	oplogDoc := append(bsonString("db", ""), bsonString("collection", "oplog.bson")...)
	if !mongoPreludeIsOplog(oplogDoc) {
		t.Fatal("expected oplog prelude to match")
	}
	userDoc := append(bsonString("db", "shop"), bsonString("collection", "users")...)
	if mongoPreludeIsOplog(userDoc) {
		t.Fatal("normal collection prelude matched as oplog")
	}
	if mongoPreludeIsOplog([]byte{0x02, 'd', 'b', 0, 0x05, 0x00}) {
		t.Fatal("truncated bson matched as oplog")
	}
}

func TestMongoDumpFailsWhenOplogProbeFails(t *testing.T) {
	journal(t)
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
ps) echo "mongo-cid" ;;
exec)
	case "$*" in
	*mongosh*) echo "MongoServerError: command hello requires authentication" >&2; exit 1 ;;
	*mongodump*) touch "$dir/dumped"; exit 0 ;;
	esac
	;;
esac
`)
	a := newApps(t.TempDir())
	engine := newMongoEngine(newBackups(a), "shop", protocol.Database{Kind: protocol.DatabaseMongo, Service: "db"})
	var out bytes.Buffer
	err := engine.dump(t.Context(), &out)
	if err == nil || !strings.Contains(err.Error(), "mongosh") {
		t.Fatalf("dump err = %v, want mongosh error", err)
	}
	if _, statErr := os.Stat(filepath.Join(bin, "dumped")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("mongodump ran even though the oplog probe failed")
	}
}

func TestMongoDumpUsesOplogFlagFromProbe(t *testing.T) {
	for _, tc := range []struct {
		name      string
		probeOut  string
		wantOplog bool
	}{
		{"replica set", "true", true},
		{"standalone", "false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
ps) echo "mongo-cid" ;;
exec)
	case "$*" in
	*mongosh*) echo "`+tc.probeOut+`" ;;
	*mongodump*) printf '%s\n' "$*" > "$dir/dump.args" ;;
	esac
	;;
esac
`)
			a := newApps(t.TempDir())
			engine := newMongoEngine(newBackups(a), "shop", protocol.Database{Kind: protocol.DatabaseMongo, Service: "db"})
			var out bytes.Buffer
			if err := engine.dump(t.Context(), &out); err != nil {
				t.Fatalf("dump: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join(bin, "dump.args"))
			if err != nil {
				t.Fatalf("read dump args: %v", err)
			}
			got := strings.Contains(string(raw), "--oplog")
			if got != tc.wantOplog {
				t.Fatalf("mongodump args = %q, want --oplog=%v", string(raw), tc.wantOplog)
			}
		})
	}
}
