package state

import (
	"slices"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func TestAppSetupShowsWhatTheManifestSays(t *testing.T) {
	repo := "git@github.com:you/shop.git"
	for name, test := range map[string]struct {
		app  daemon.AppStatus
		want []SetupFact
	}{
		"compose on a branch": {
			daemon.AppStatus{Manifest: "moin.staging.yml", Folder: "apps/web", Build: "compose", BuildFile: "compose.yml", Repo: repo, Branch: "main", Commit: "0123456789abcdef"},
			[]SetupFact{{"File", "apps/web/moin.staging.yml"}, {"Build", "compose · compose.yml"}, {"Volumes", "in compose.yml"}, {"Deploys", "each push to main · " + repo}, {"Commit", "0123456"}},
		},
		"image on a tag that waits": {
			daemon.AppStatus{Manifest: "moin.yml", Folder: ".", Build: "image", Image: "ghcr.io/you/shop:abc", Volumes: []string{"./data:/app/data"}, Repo: repo, Tag: "v*", Waiting: "ghcr.io/you/shop:def"},
			[]SetupFact{{"File", "moin.yml"}, {"Build", "image · ghcr.io/you/shop:abc"}, {"Volumes", "./data:/app/data"}, {"Deploys", "each new tag v* · " + repo}, {"Waiting for", "ghcr.io/you/shop:def"}},
		},
		"railpack by hand": {
			daemon.AppStatus{Manifest: "moin.yml", Build: "railpack"},
			[]SetupFact{{"File", "moin.yml"}, {"Build", "railpack"}, {"Volumes", "none, the app keeps no files"}, {"Deploys", "by hand"}},
		},
		"nothing live yet": {daemon.AppStatus{}, nil},
	} {
		if got := AppSetup(test.app); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %v, want %v", name, got, test.want)
		}
	}
}
