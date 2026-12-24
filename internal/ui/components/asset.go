package components

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

//go:embed css fonts icons js
var Files embed.FS

func AssetURL(path string) string {
	rest, ok := strings.CutPrefix(path, "/assets/")
	if !ok {
		return path
	}
	return "/assets/" + build.Version + "/" + rest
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
