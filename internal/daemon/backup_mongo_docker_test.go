//go:build docker

package daemon

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestBackupMongo(t *testing.T) {
	login := map[string]any{"MONGO_INITDB_ROOT_USERNAME": "root", "MONGO_INITDB_ROOT_PASSWORD": "s3'cret\" x"}
	for name, db := range map[string]map[string]any{
		"mongo:7":             {"image": "mongo:7", "environment": login},
		"mongo:8":             {"image": "mongo:8", "environment": login},
		"mongo:8 replica set": {"image": "mongo:8", "command": []string{"mongod", "--replSet", "rs0"}},
	} {
		t.Run(name, func(t *testing.T) { testBackupMongo(t, db, strings.Contains(name, "replica set")) })
	}
}

func testBackupMongo(t *testing.T, db map[string]any, replicaSet bool) {
	app := fmt.Sprintf("bk-mongo-%d", time.Now().UnixNano()%1e6)
	compose := map[string]any{"services": map[string]any{
		"web": map[string]any{"image": "alpine:latest", "command": []string{"sleep", "infinity"}, "init": true},
		"db":  db,
	}}
	database := protocol.Database{Path: protocol.ServiceKey(protocol.DatabaseMongo, "db"), Kind: protocol.DatabaseMongo, Service: "db"}
	test := newBackupTest(t, app, compose, database)
	engine := newMongoEngine(test.b, app, database)
	target, err := engine.target(test.ctx)
	if err == nil {
		err = waitFor(test.ctx, target.container, target.takesWrites)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, err := target.hasOplog(test.ctx); err != nil || got != replicaSet {
		t.Fatalf("hasOplog = (%v, %v), want (%v, nil)", got, err, replicaSet)
	}
	js := func(script string) string {
		t.Helper()
		out, err := target.js(test.ctx, script)
		if err != nil {
			t.Fatalf("%s: %v", script, err)
		}
		return out
	}
	rows := func() string {
		return js(`print(db.getSiblingDB("shop").notes.find().sort({_id: 1}).toArray().map((note) => note.body).join(","));`)
	}
	js(`const shop = db.getSiblingDB("shop");
shop.notes.insertMany([{_id: 1, body: "a", picture: BinData(0, "AP8nIlwK")}, {_id: 2, body: "b"}]);
shop.notes.createIndex({body: 1}, {unique: true});
db.getSiblingDB("wiki").pages.insertOne({title: "home"});`)
	if size, err := engine.Size(test.ctx); err != nil || size == 0 {
		t.Fatalf("the size: %d %v", size, err)
	}

	test.b.tick(test.ctx)
	first := test.list()[0]
	test.b.saveStates()
	if status := newBackups(test.a).status(test.ctx, app, database, false); status.CheckError != "" || status.CheckedBackup != first.ID {
		t.Fatalf("the first backup was not checked before its upload: %+v", status)
	}
	js(`db.getSiblingDB("shop").notes.insertOne({_id: 3, body: "c"}); db.getSiblingDB("later").things.insertOne({});`)
	second := test.backupNow()
	test.encryptedForBoth(second)

	from := mustBackup(t, test, second.ID)
	if from.size == 0 {
		t.Fatal("the backup carries no note of its size")
	}
	gotOplog, rest := mongoArchiveHasOplog(from.backup)
	if gotOplog != replicaSet {
		t.Fatalf("archive has oplog = %v, want %v", gotOplog, replicaSet)
	}
	unzipped, err := gzip.NewReader(rest)
	if err != nil {
		t.Fatal(err)
	}
	start := make([]byte, 4)
	if _, err := unzipped.Read(start); err != nil || !bytes.Equal(start, []byte{0x6d, 0xe2, 0x99, 0x81}) {
		t.Fatalf("the backup is no archive of mongodump: %x %v", start, err)
	}

	if state := test.restore(protocol.BackupRestore{Backup: first.ID}); state.State != protocol.RestoreDone {
		t.Fatalf("restore to the first backup: %+v", state)
	}
	if got := rows(); got != "a,b" || !test.running() {
		t.Fatalf("after the restore: %q, running %v", got, test.running())
	}
	if got := js(`const shop = db.getSiblingDB("shop");
print(shop.notes.findOne({_id: 1}).picture.toString("base64"), shop.notes.getIndexes().length, db.getSiblingDB("wiki").pages.countDocuments(), databases().map((d) => d.name).join(","));`); got != "AP8nIlwK 2 1 shop,wiki" {
		t.Fatalf("after the restore: %q", got)
	}
	undos, _ := engine.Undos(test.ctx)
	if len(undos) != 1 || undos[0].Size == 0 {
		t.Fatalf("undos %+v", undos)
	}
	if state := test.restore(protocol.BackupRestore{Undo: undos[0].ID}); state.State != protocol.RestoreDone {
		t.Fatalf("undo: %+v", state)
	}
	if got := rows(); got != "a,b,c" {
		t.Fatalf("after the undo: %q", got)
	}
	if undos, _ := engine.Undos(test.ctx); len(undos) != 1 {
		t.Fatalf("undos after the undo: %+v", undos)
	}

	if why := test.check(); why != "" {
		t.Fatalf("the check failed: %s", why)
	}
	if out, _ := exec.Command("docker", "ps", "-a", "-q", "--filter", "name="+tempName("check-")).Output(); len(bytes.TrimSpace(out)) != 0 {
		t.Fatalf("the check left its container: %s", out)
	}

	test.putBroken()
	broken := test.list()[0]
	if state := test.restore(protocol.BackupRestore{Backup: broken.ID}); state.State != protocol.RestoreFailed || !strings.Contains(state.Error, "as it was before") {
		t.Fatalf("restore to a broken backup: %+v", state)
	}
	if got := rows(); got != "a,b,c" || !test.running() {
		t.Fatalf("after the restore to a broken backup: %q, running %v", got, test.running())
	}

	for _, step := range []string{"before", "halfway"} {
		others, err := test.b.otherServices(app, "db")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := test.b.apps.stopServices(test.ctx, app, others...); err != nil {
			t.Fatal(err)
		}
		mark := test.killed()
		if step == "halfway" {
			if err := engine.keep(test.ctx, mark.Undo); err != nil {
				t.Fatal(err)
			}
			js(`db.getSiblingDB("wiki").dropDatabase(); db.getSiblingDB("shop").notes.deleteMany({});`)
		}
		test.b.recover(test.ctx)
		state := test.stateOf(mark.ID)
		if state.State != protocol.RestoreFailed || !strings.Contains(state.Error, "as it was before") {
			t.Fatalf("cut off %s: %+v", step, state)
		}
		if got := rows(); got != "a,b,c" || !test.running() {
			t.Fatalf("cut off %s: %q, running %v", step, got, test.running())
		}
	}
	if undos, _ := engine.Undos(test.ctx); len(undos) != 1 {
		t.Fatalf("a restore that was cut off left its undo: %+v", undos)
	}

	if why := test.check(); !strings.Contains(why, "did not restore") {
		t.Fatalf("a broken backup passed the check: %q", why)
	}
	if listed, err := test.listed(); err != nil || len(listed) != 1 || listed[0].Database != "mongo-db" || listed[0].Kind != "mongo" {
		t.Fatalf("listed %+v %v", listed, err)
	}
}
