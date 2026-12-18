package daemon

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

type lockBucket struct {
	locked   bool
	versions bool
	noDelete bool
	readOnly bool
	objects  map[string]bool
}

func (l *lockBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if l.objects == nil {
		l.objects = map[string]bool{}
	}
	has := l.objects[r.URL.Path]
	switch r.Method {
	case http.MethodPut:
		if l.readOnly || l.locked && has {
			refuse(w)
			return
		}
		l.objects[r.URL.Path] = true
		if l.versions {
			w.Header().Set("x-amz-version-id", "v1")
		}
	case http.MethodHead:
		if !has {
			w.WriteHeader(http.StatusNotFound)
		}
	case http.MethodDelete:
		if l.locked && has || l.versions || l.noDelete {
			refuse(w)
			return
		}
		delete(l.objects, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}
}

func refuse(w http.ResponseWriter) {
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`)
}

var earlierCheck = map[string]bool{"/b/prod/" + build.Name + "-lock-check": true}

func TestCheckBucket(t *testing.T) {
	cases := []struct {
		name   string
		bucket lockBucket
		locked bool
		fails  bool
	}{
		{"deletes", lockBucket{}, false, false},
		{"refuses the delete and the overwrite", lockBucket{locked: true}, true, false},
		{"keeps versions", lockBucket{versions: true}, true, false},
		{"keys that can't delete", lockBucket{noDelete: true}, false, false},
		{"refuses to overwrite an earlier check", lockBucket{locked: true, objects: earlierCheck}, true, false},
		{"read-only keys and an earlier check", lockBucket{readOnly: true, objects: earlierCheck}, false, true},
		{"refuses every write", lockBucket{readOnly: true}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.bucket.objects = maps.Clone(c.bucket.objects)
			server := httptest.NewServer(&c.bucket)
			defer server.Close()
			config := Config{Name: "prod", Bucket: &Bucket{Bucket: "b", Endpoint: server.URL, AccessKey: "k", SecretKey: "s"}}
			locked, err := checkBucket(context.Background(), config)
			if locked != c.locked || (err != nil) != c.fails {
				t.Fatalf("locked %v, err %v", locked, err)
			}
		})
	}
}

func TestBucketNeeds(t *testing.T) {
	needs := bucketNeeds(Config{Name: "prod", Bucket: &Bucket{}})
	if len(needs) != 1 || !needs[0].Soft || needs[0].Command != "moin backups --server prod" {
		t.Fatalf("not locked: %+v", needs)
	}
	if needs := bucketNeeds(Config{Name: "prod", Bucket: &Bucket{Locked: true}}); len(needs) != 0 {
		t.Fatalf("locked: %+v", needs)
	}
	if needs := bucketNeeds(Config{Name: "prod"}); len(needs) != 0 {
		t.Fatalf("no bucket: %+v", needs)
	}
}
