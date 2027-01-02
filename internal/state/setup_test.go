package state

import (
	"slices"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func TestAppSetupShowsWhatTheManifestSays(t *testing.T) {
	for name, test := range map[string]struct {
		app  daemon.AppStatus
		want []SetupFact
	}{
		"compose by hand": {
			daemon.AppStatus{Manifest: "moin.staging.yml", Folder: "apps/web", Build: "compose", BuildFile: "compose.yml"},
			[]SetupFact{{"File", "apps/web/moin.staging.yml"}, {"Build", "compose · compose.yml"}, {"Volumes", "in compose.yml"}, {"Deploys", "by hand"}},
		},
		"image by hand": {
			daemon.AppStatus{Manifest: "moin.yml", Folder: ".", Build: "image", Image: "ghcr.io/you/shop:abc", Volumes: []string{"./data:/app/data"}},
			[]SetupFact{{"File", "moin.yml"}, {"Build", "image · ghcr.io/you/shop:abc"}, {"Volumes", "./data:/app/data"}, {"Deploys", "by hand"}},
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
