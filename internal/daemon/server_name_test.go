package daemon

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

// A new name is a DNS label: lowercase letters, digits and dashes, at
// most 63, starting and ending with a letter or digit.
func TestCheckServerName(t *testing.T) {
	for _, name := range []string{"web-1", "a", "prod", "2nd", strings.Repeat("a", 63)} {
		if err := CheckServerName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", "Web-1", "web_1", "web.1", "-web", "web-", "web 1", strings.Repeat("a", 64)} {
		if err := CheckServerName(name); err == nil || !strings.Contains(err.Error(), "lowercase letters, digits and dashes") {
			t.Errorf("%q: got %v", name, err)
		}
	}
}

// A rename writes the new name. The old one goes to former_names when
// the server has a bucket, where its copies are. A name it had before
// is its own again.
func TestRenameServerHere(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	// No tailscale here: the test never renames this computer.
	t.Setenv("PATH", t.TempDir())
	bucket := &Bucket{Bucket: "b", AccessKey: "k", SecretKey: "s"}
	if err := changeConfig(func(config *Config) error {
		config.Name, config.Bucket = "shop-server", bucket
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Web_2", "shop-server"} {
		if _, err := RenameServerHere(t.Context(), name); err == nil {
			t.Errorf("renamed to %q", name)
		}
	}
	for _, c := range []struct {
		name   string
		former []string
	}{
		{"web-2", []string{"shop-server"}},
		{"web-3", []string{"shop-server", "web-2"}},
		{"shop-server", []string{"web-2", "web-3"}},
	} {
		renamed, err := RenameServerHere(t.Context(), c.name)
		if err != nil {
			t.Fatal(err)
		}
		config, err := readConfig()
		if err != nil {
			t.Fatal(err)
		}
		if config.Name != c.name || !slices.Equal(config.FormerNames, c.former) || !slices.Equal(renamed.FormerNames, c.former) {
			t.Errorf("after the rename to %s: name %s, former names %v and %v, want %v", c.name, config.Name, config.FormerNames, renamed.FormerNames, c.former)
		}
	}
	// A server without a name takes the one of its hostname too.
	if hostname, _ := os.Hostname(); CheckServerName(hostname) == nil {
		if err := changeConfig(func(config *Config) error { config.Name, config.FormerNames = "", nil; return nil }); err != nil {
			t.Fatal(err)
		}
		if renamed, err := RenameServerHere(t.Context(), hostname); err != nil || len(renamed.FormerNames) != 0 {
			t.Errorf("an unnamed server named after its hostname: %+v, %v", renamed, err)
		}
	}
	// Without a bucket no folder holds copies: no former name.
	if err := changeConfig(func(config *Config) error {
		config.Bucket, config.FormerNames = nil, nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if renamed, err := RenameServerHere(t.Context(), "web-4"); err != nil || len(renamed.FormerNames) != 0 {
		t.Errorf("a rename without a bucket: %+v, %v", renamed, err)
	}
}

// The copies of a database are in every folder of the server: its name
// ("") and its former names. A copy in a former folder is read from there,
// pruned like any other, and a former name whose folder has no copy left
// goes from the config. A lock check's file is no copy.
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
	// prod/ has only the lock check left, old/ a copy of blog.
	if got := b.config().FormerNames; !slices.Equal(got, []string{"old"}) {
		t.Errorf("former names %v, want old", got)
	}
}
