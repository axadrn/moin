package daemon

import (
	"cmp"
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func TestFormerNames(t *testing.T) {
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Keep: "1d"}}}})
	config := b.config()
	config.Name, config.FormerNames = "web-2", []string{"prod", "old"}
	if err := changeConfig(func(c *Config) error { *c = config; return nil }); err != nil {
		t.Fatal(err)
	}
	b.load = LoadConfig
	if got := b.folders(); !slices.Equal(got, []string{"", "prod", "old"}) {
		t.Fatalf("folders %v", got)
	}
	now := time.Now().UTC()
	put := func(former, app string, age time.Duration) string {
		id := protocol.NewCopyID(now.Add(-age))
		_, folder, _ := b.where(app, database, former)
		bucket.objects[*copyKey(folder, protocol.Copy{ID: id}, database)] = []byte(cmp.Or(former, "web-2"))
		return id
	}
	for _, age := range []time.Duration{time.Hour, 2 * time.Hour, 3 * time.Hour} {
		put("", "shop", age)
	}
	inProd := put("prod", "shop", 5*day)
	inOld := put("old", "shop", 5*day)
	put("old", "blog", 5*day)
	bucket.objects["prod/"+build.Name+"-lock-check"] = []byte(lockCheckText)
	copies, err := b.copies(t.Context(), "shop", database)
	if err != nil || len(copies) != 5 {
		t.Fatalf("copies %+v, %v", copies, err)
	}
	if own := slices.IndexFunc(copies, func(copy protocol.Copy) bool { return copy.Folder != "" }); own != 3 {
		t.Errorf("the copies of web-2/ say a folder: %+v", copies)
	}
	at := slices.IndexFunc(copies, func(copy protocol.Copy) bool { return copy.ID == inProd })
	if at < 0 || copies[at].Folder != "prod" {
		t.Fatalf("the copy in prod/: %+v", copies)
	}
	body, _, err := b.readCopy(t.Context(), "shop", database, copies[at])
	if err != nil {
		t.Fatal(err)
	}
	if read, _ := io.ReadAll(body); string(read) != "prod" {
		t.Errorf("read %q from prod/", read)
	}
	body.Close()
	if err := b.prune(context.Background(), "shop", database, copies); err != nil {
		t.Fatal(err)
	}
	slices.Sort(bucket.deleted)
	want := []string{inOld + ".db.gz.age", inProd + ".db.gz.age"}
	slices.Sort(want)
	if !slices.Equal(bucket.deleted, want) {
		t.Fatalf("deleted %v, want %v", bucket.deleted, want)
	}
	if got := b.config().FormerNames; !slices.Equal(got, []string{"old"}) {
		t.Errorf("former names %v, want old", got)
	}
}
