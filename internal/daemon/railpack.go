package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const (
	railpackVersion  = "0.43.0"
	railpackFrontend = "ghcr.io/railwayapp/railpack-frontend:v" + railpackVersion
	railpackPlan     = "railpack-plan.json"
	railpackInfo     = "railpack-info.json"
	railpackPort     = 8080
)

var railpackSums = map[string]string{
	"arm64": "732ece14eb4f4676a43ebba19431f954edf7b130acb76159ef0f2ff86ac42ac9",
	"amd64": "248a8f60f36854aabed6124113631078a802de3461660855fc4de9c26065c1fb",
}

var railpackArch = map[string]string{"arm64": "arm64", "amd64": "x86_64"}

func (a *apps) railpackBinary(ctx context.Context) (string, error) {
	if path := build.Getenv("RAILPACK_BINARY"); path != "" {
		return path, nil
	}
	sum, ok := railpackSums[runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("Railpack has no build for %s: add a Dockerfile to the repo", runtime.GOARCH)
	}
	dir := filepath.Join(filepath.Dir(a.dir), "bin")
	path := filepath.Join(dir, "railpack-"+railpackVersion)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	url := fmt.Sprintf("https://github.com/railwayapp/railpack/releases/download/v%s/railpack-v%s-%s-unknown-linux-musl.tar.gz", railpackVersion, railpackVersion, railpackArch[runtime.GOARCH])
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("download Railpack: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download Railpack: %s", response.Status)
	}
	archive, err := io.ReadAll(io.LimitReader(response.Body, 200<<20))
	if err != nil {
		return "", fmt.Errorf("download Railpack: %w", err)
	}
	got := sha256.Sum256(archive)
	if hex.EncodeToString(got[:]) != sum {
		return "", errors.New("the Railpack download does not match its checksum: not using it")
	}
	binary, err := untarFile(archive, "railpack")
	if err != nil {
		return "", fmt.Errorf("unpack Railpack: %w", err)
	}
	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return "", err
	}
	temp := path + ".new"
	err = os.WriteFile(temp, binary, 0o755)
	if err != nil {
		return "", err
	}
	return path, os.Rename(temp, path)
}

func untarFile(archive []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err != nil {
			return nil, fmt.Errorf("%s is not in the archive", name)
		}
		if header.Typeflag == tar.TypeReg && filepath.Base(header.Name) == name {
			return io.ReadAll(io.LimitReader(reader, 200<<20))
		}
	}
}

func railpackCompose(app string) string {
	return fmt.Sprintf(`services:
  web:
    build:
      context: .
      dockerfile: ../%s
      args:
        BUILDKIT_SYNTAX: %s
        cache-key: %s
    environment:
      PORT: "%d"
      DATA_DIR: /data
    volumes:
      - ./data:/data
`, railpackPlan, railpackFrontend, prefixed(app), railpackPort)
}

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func railpackPrepareArgs(src, release string, env map[string]string) []string {
	args := []string{"prepare", src, "--plan-out", filepath.Join(release, railpackPlan), "--info-out", filepath.Join(release, railpackInfo)}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if !envNamePattern.MatchString(name) {
			continue
		}
		if strings.HasPrefix(name, "RAILPACK_") {
			args = append(args, "--env", name+"="+env[name])
			continue
		}
		args = append(args, "--env", name+"=set")
	}
	return args
}

type railpackInfoFile struct {
	Success           bool     `json:"success"`
	DetectedProviders []string `json:"detectedProviders"`
	ResolvedPackages  map[string]struct {
		Name            string `json:"name"`
		ResolvedVersion string `json:"resolvedVersion"`
	} `json:"resolvedPackages"`
	Logs []struct {
		Level string `json:"Level"`
		Msg   string `json:"Msg"`
	} `json:"logs"`
}

type railpackPlanFile struct {
	Deploy struct {
		StartCommand string `json:"startCommand"`
	} `json:"deploy"`
}

var providerNames = map[string]string{
	"node": "Node", "python": "Python", "ruby": "Ruby", "php": "PHP", "golang": "Go",
	"java": "Java", "rust": "Rust", "elixir": "Elixir", "deno": "Deno", "dotnet": ".NET",
	"staticfile": "Static site", "gleam": "Gleam", "cpp": "C++", "shell": "Shell", "zig": "Zig",
}

func railpackSummary(info railpackInfoFile, plan railpackPlanFile) string {
	parts := []string{}
	for _, provider := range info.DetectedProviders {
		name := providerNames[provider]
		if name == "" {
			name = provider
		}
		if pkg, ok := info.ResolvedPackages[provider]; ok && pkg.ResolvedVersion != "" {
			name += " " + pkg.ResolvedVersion
		} else if provider == "node" {
			if pkg, ok := info.ResolvedPackages["bun"]; ok && pkg.ResolvedVersion != "" {
				name = "Bun " + pkg.ResolvedVersion
			}
		}
		parts = append(parts, name)
	}
	summary := strings.Join(parts, ", ")
	if summary == "" {
		summary = "unknown language"
	}
	if plan.Deploy.StartCommand != "" {
		summary += ", start: " + plan.Deploy.StartCommand
	}
	return summary
}

func railpackErrors(info railpackInfoFile) string {
	lines := []string{}
	for _, log := range info.Logs {
		if strings.EqualFold(log.Level, "error") && log.Msg != "" {
			lines = append(lines, log.Msg)
		}
	}
	return strings.Join(lines, "; ")
}

func (a *apps) railpackPrepare(ctx context.Context, src, release string, env map[string]string) (string, error) {
	binary, err := a.railpackBinary(ctx)
	if err != nil {
		return "", err
	}
	args := railpackPrepareArgs(src, release, env)
	var output []byte
	for attempt := 0; attempt < 2; attempt++ {
		command := exec.CommandContext(ctx, binary, args...)
		command.Env = append(os.Environ(), "NO_COLOR=1")
		output, err = command.CombinedOutput()
		var exit *exec.ExitError
		if err == nil || !errors.As(err, &exit) || exit.ExitCode() != 75 {
			break
		}
	}
	var info railpackInfoFile
	body, _ := os.ReadFile(filepath.Join(release, railpackInfo))
	_ = json.Unmarshal(body, &info)
	if err != nil || !info.Success {
		reason := railpackErrors(info)
		if reason == "" {
			reason = lastLine(string(output))
		}
		if reason == "" && err != nil {
			reason = err.Error()
		}
		return "", fmt.Errorf("Railpack cannot build this repo: %s. Add a Dockerfile, or a compose.yml, to tell %s how", strings.TrimSuffix(reason, "."), build.Name)
	}
	var plan railpackPlanFile
	body, err = os.ReadFile(filepath.Join(release, railpackPlan))
	if err != nil {
		return "", fmt.Errorf("Railpack wrote no build plan: %w", err)
	}
	_ = json.Unmarshal(body, &plan)
	return railpackSummary(info, plan), nil
}

func railpackSecrets(config, service map[string]any, env map[string]string) {
	build, _ := service["build"].(map[string]any)
	if build == nil || len(env) == 0 {
		return
	}
	names := make([]string, 0, len(env))
	for name := range env {
		if envNamePattern.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	secrets, _ := config["secrets"].(map[string]any)
	if secrets == nil {
		secrets = map[string]any{}
	}
	hash := sha256.New()
	list := make([]any, 0, len(names))
	for _, name := range names {
		secrets[name] = map[string]any{"environment": name}
		list = append(list, name)
		fmt.Fprintf(hash, "%s=%s\n", name, env[name])
	}
	config["secrets"] = secrets
	build["secrets"] = list
	args, _ := build["args"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	args["secrets-hash"] = hex.EncodeToString(hash.Sum(nil))
	build["args"] = args
}
