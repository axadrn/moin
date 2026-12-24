package ui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
)

//go:embed assets
var Files embed.FS

func Handler() http.Handler {
	sub, err := fs.Sub(Files, "assets")
	if err != nil {
		panic(err)
	}
	bundle := bundleJS(sub)
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "web.js" {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Content-Length", strconv.Itoa(len(bundle)))
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(bundle)
			}
			return
		}
		files.ServeHTTP(w, r)
	})
}

func bundleJS(sub fs.FS) []byte {
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		panic(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".js") {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	var buf bytes.Buffer
	buf.WriteString("(() => {\n")
	for _, name := range names {
		data, err := fs.ReadFile(sub, name)
		if err != nil {
			panic(err)
		}
		buf.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			buf.WriteByte('\n')
		}
	}
	buf.WriteString("})();\n")
	return buf.Bytes()
}
