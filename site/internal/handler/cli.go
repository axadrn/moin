package handler

import (
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/site/internal/model"
)

//go:embed cli.sh
var cliScript string

func CLIScript(appURL string) http.HandlerFunc {
	appURL = strings.TrimRight(appURL, "/")
	script := fmt.Sprintf(cliScript, appURL, build.Name, model.Repo, strings.TrimSuffix(allowedSigners(build.ReleaseKeys), "\n"))
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(script))
	}
}

func allowedSigners(keys []string) string {
	var lines strings.Builder
	for _, encoded := range keys {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(raw) != 32 {
			panic("a release key is not an Ed25519 public key: " + encoded)
		}
		var blob []byte
		for _, part := range [][]byte{[]byte("ssh-ed25519"), raw} {
			blob = binary.BigEndian.AppendUint32(blob, uint32(len(part)))
			blob = append(blob, part...)
		}
		fmt.Fprintf(&lines, "%s-release ssh-ed25519 %s\n", build.Name, base64.StdEncoding.EncodeToString(blob))
	}
	return lines.String()
}
