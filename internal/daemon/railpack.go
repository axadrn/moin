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
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/dotenv"
)

const (
	railpackVersion  = "0.43.0"
	railpackFrontend = "ghcr.io/railwayapp/railpack-frontend:v" + railpackVersion + "@sha256:355ef61fae6f2551103cd8b10c710cb07167dd353d561f15c69b8d7ac1c676cc"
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
	sum := railpackSums[runtime.GOARCH]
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
	file, err := os.CreateTemp(dir, filepath.Base(path)+".new-*")
	if err != nil {
		return "", err
	}
	temp := file.Name()
	defer os.Remove(temp)
	_, err = file.Write(binary)
	if err == nil {
		err = file.Chmod(0o755)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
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

func railpackBuild(app string) map[string]any {
	return map[string]any{
		"context":    ".",
		"dockerfile": "../" + railpackPlan,
		"args":       map[string]any{"BUILDKIT_SYNTAX": railpackFrontend, "cache-key": app},
	}
}

func railpackPrepareArgs(src, dir string, env map[string]string) []string {
	args := []string{"prepare", src, "--plan-out", filepath.Join(dir, railpackPlan), "--info-out", filepath.Join(dir, railpackInfo)}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if !dotenv.ValidKey(name) {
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
		Source          string `json:"source"`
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

func railpackSummary(info railpackInfoFile, plan railpackPlanFile) string {
	parts := []string{}
	for _, provider := range info.DetectedProviders {
		name := provider
		if pkg, ok := info.ResolvedPackages[provider]; ok && pkg.ResolvedVersion != "" {
			name += " " + pkg.ResolvedVersion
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

var railpackLanguages = []string{"bun", "deno", "dotnet", "elixir", "gleam", "go", "java", "node", "php", "python", "ruby", "rust"}

func railpackUnpinned(info railpackInfoFile) map[string]string {
	unpinned := map[string]string{}
	for _, language := range railpackLanguages {
		pkg := info.ResolvedPackages[language]
		if pkg.Source != "railpack default" {
			continue
		}
		parts := strings.SplitN(pkg.ResolvedVersion, ".", 3)
		unpinned[language] = strings.Join(parts[:min(len(parts), 2)], ".")
	}
	return unpinned
}

func checkRailpackVersions(info railpackInfoFile) error {
	unpinned := railpackUnpinned(info)
	if len(unpinned) == 0 {
		return nil
	}
	body, err := json.Marshal(map[string]any{"packages": unpinned})
	if err != nil {
		return err
	}
	names := strings.Join(slices.Sorted(maps.Keys(unpinned)), " and ")
	return fmt.Errorf("your repo does not say which version of %s it needs, so the next build could get another one. Commit a railpack.json with `%s`, or raise the number", names, body)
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

func (a *apps) railpackPrepare(ctx context.Context, src, dir string, env map[string]string) (string, error) {
	binary, err := a.railpackBinary(ctx)
	if err != nil {
		return "", err
	}
	args := railpackPrepareArgs(src, dir, env)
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
	body, _ := os.ReadFile(filepath.Join(dir, railpackInfo))
	_ = json.Unmarshal(body, &info)
	if err != nil || !info.Success {
		reason := railpackErrors(info)
		if reason == "" {
			reason = lastLine(string(output))
		}
		if reason == "" && err != nil {
			reason = err.Error()
		}
		return "", fmt.Errorf("Railpack cannot build this repo: %s. Write a Dockerfile and set from: with dockerfile: Dockerfile in %s", strings.TrimSuffix(reason, "."), manifestFileName())
	}
	if err := checkRailpackVersions(info); err != nil {
		return "", err
	}
	var plan railpackPlanFile
	body, err = os.ReadFile(filepath.Join(dir, railpackPlan))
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
	secrets, _ := config["secrets"].(map[string]any)
	if secrets == nil {
		secrets = map[string]any{}
	}
	hash := sha256.New()
	list := []any{}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if !dotenv.ValidKey(name) {
			continue
		}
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
