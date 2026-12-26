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

//go:embed theme *.css *.js
var Files embed.FS

var themeCSS = []string{
	"theme/theme.css",
	"theme/base.css",
	"theme/layout.css",
}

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
	css, _ := cssPaths(files)
	js, _ := jsPaths(files)
	paths := make([]string, 0, len(css)+len(js))
	paths = append(paths, css...)
	paths = append(paths, js...)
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

func AssetURL(p string) string {
	rest, ok := strings.CutPrefix(p, "/assets/")
	if !ok {
		return p
	}
	return "/assets/" + AssetTag() + "/" + rest
}

func Handler(files fs.FS) http.Handler {
	var cachedCSS []byte
	var cachedCSSErr error
	var cachedJS []byte
	var cachedJSErr error
	_, immutable := files.(embed.FS)
	if immutable {
		cachedCSS, cachedCSSErr = assembleCSS(files)
		cachedJS, cachedJSErr = assembleJS(files)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		switch name {
		case "css/components.css":
			if immutable {
				writeBundle(w, r, "text/css; charset=utf-8", cachedCSS, cachedCSSErr)
				return
			}
			body, err := assembleCSS(files)
			writeBundle(w, r, "text/css; charset=utf-8", body, err)
			return
		case "js/components.js":
			if immutable {
				writeBundle(w, r, "text/javascript; charset=utf-8", cachedJS, cachedJSErr)
				return
			}
			body, err := assembleJS(files)
			writeBundle(w, r, "text/javascript; charset=utf-8", body, err)
			return
		}
		if strings.HasPrefix(name, "fonts/") || strings.HasPrefix(name, "icons/") {
			target := "theme/" + name
			if info, err := fs.Stat(files, target); err == nil && !info.IsDir() {
				http.ServeFileFS(w, r, files, target)
				return
			}
		}
		w.Header().Del("Cache-Control")
		http.NotFound(w, r)
	})
}

func writeBundle(w http.ResponseWriter, r *http.Request, contentType string, body []byte, err error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(body)
}

func cssPaths(files fs.FS) ([]string, error) {
	top, err := dirFiles(files, ".", ".css")
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(themeCSS)+len(top))
	paths = append(paths, themeCSS...)
	paths = append(paths, top...)
	return paths, nil
}

func jsPaths(files fs.FS) ([]string, error) {
	themeJS, err := dirFiles(files, "theme", ".js")
	if err != nil {
		return nil, err
	}
	top, err := dirFiles(files, ".", ".js")
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(themeJS)+len(top))
	paths = append(paths, themeJS...)
	paths = append(paths, top...)
	return paths, nil
}

func dirFiles(files fs.FS, dir, suffix string) ([]string, error) {
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), suffix) {
			continue
		}
		if dir == "." {
			names = append(names, entry.Name())
		} else {
			names = append(names, dir+"/"+entry.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func assembleCSS(files fs.FS) ([]byte, error) {
	paths, err := cssPaths(files)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for i, p := range paths {
		chunk, err := fs.ReadFile(files, p)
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

func assembleJS(files fs.FS) ([]byte, error) {
	paths, err := jsPaths(files)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for i, p := range paths {
		chunk, err := fs.ReadFile(files, p)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("(() => {\n")
		out.Write(bytes.TrimSpace(chunk))
		out.WriteString("\n})();\n")
	}
	return out.Bytes(), nil
}
