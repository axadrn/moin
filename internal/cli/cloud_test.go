package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

func TestCloudSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_CLOUD_URL", "http://localhost:8090/")
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Fatalf("before login: %v", err)
	}
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	file, _ := cloudSessionFile()
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 || filepath.Base(file) != "cloud.json" {
		t.Fatalf("session file: %v %v", info.Mode(), err)
	}
	if session, err := loadCloudSession(); err != nil || session.Token != "secret" || session.URL != "http://localhost:8090" {
		t.Fatalf("session = %+v, %v", session, err)
	}
	t.Setenv("MOIN_CLOUD_URL", "")
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Errorf("a session of another moin cloud: %v", err)
	}
	if copies := inCloud(context.Background(), "prod", "", "shop", io.Discard); copies != nil {
		t.Errorf("a computer that is not signed in lists copies of moin cloud: %+v", copies)
	}
}

func TestCloudLogout(t *testing.T) {
	ended := ""
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/cli/logout" {
			http.NotFound(w, r)
			return
		}
		ended = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer cloud.Close()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "logout"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if ended != "Bearer secret" {
		t.Errorf("moin cloud got %q", ended)
	}
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Errorf("the session is still on this computer: %v", err)
	}
	out.Reset()
	if err := run(context.Background(), []string{"cloud", "logout"}, nil, &out); err != nil || !strings.Contains(out.String(), "not signed in") {
		t.Errorf("twice: %q, %v", out.String(), err)
	}

	cloud.Close()
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(context.Background(), []string{"cloud", "logout"}, nil, &out); err != nil || !strings.Contains(out.String(), "/cloud/settings") {
		t.Errorf("moin cloud away: %q, %v", out.String(), err)
	}
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Errorf("moin cloud away, the session is still on this computer: %v", err)
	}
}
