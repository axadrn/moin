package components

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/axadrn/moin/internal/build"
)

//go:embed css fonts icons js
var Files embed.FS

var (
	devTagOnce sync.Once
	devTag     string
)

func AssetTag() string {
	if build.Version != "" && build.Version != "dev" {
		return build.Version
	}
	devTagOnce.Do(func() {
		devTag = "dev-" + computeDevTag(Files)
	})
	return devTag
}

func computeDevTag(files fs.FS) string {
	var paths []string
	for _, spec := range []struct {
		dir    string
		suffix string
	}{
		{"css", ".css"},
		{"js", ".js"},
	} {
		entries, err := fs.ReadDir(files, spec.dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), spec.suffix) {
				continue
			}
			paths = append(paths, spec.dir+"/"+entry.Name())
		}
	}
	slices.Sort(paths)
	sum := sha256.New()
	for _, p := range paths {
		data, err := fs.ReadFile(files, p)
		if err != nil {
			continue
		}
		sum.Write([]byte(p))
		sum.Write([]byte{0})
		sum.Write(data)
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))[:12]
}

func AssetURL(path string) string {
	rest, ok := strings.CutPrefix(path, "/assets/")
	if !ok {
		return path
	}
	return "/assets/" + AssetTag() + "/" + rest
}

func Handler(files fs.FS) http.Handler {
	static := http.FileServerFS(files)
	var cached []byte
	var cachedErr error
	_, immutable := files.(embed.FS)
	if immutable {
		cached, cachedErr = assembleCSS(files)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "css/components.css" {
			if immutable {
				writeCSS(w, r, cached, cachedErr)
				return
			}
			body, err := assembleCSS(files)
			writeCSS(w, r, body, err)
			return
		}
		static.ServeHTTP(w, r)
	})
}

func writeCSS(w http.ResponseWriter, r *http.Request, body []byte, err error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(body)
}

func assembleCSS(files fs.FS) ([]byte, error) {
	entries, err := fs.ReadDir(files, "css")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".css") {
			continue
		}
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	var out bytes.Buffer
	for i, name := range names {
		chunk, err := fs.ReadFile(files, "css/"+name)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteByte('\n')
		}
		out.Write(chunk)
	}
	return out.Bytes(), nil
}
