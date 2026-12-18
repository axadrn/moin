package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/axadrn/moin/protocol"
)

func (a *apps) resolve(ctx context.Context, app, src, image string) (map[string]any, protocol.Detected, error) {
	detected := protocol.Detected{Kind: "compose"}
	if composePath(src) == "" {
		env, err := a.env(app)
		if err != nil {
			return nil, detected, err
		}
		detected.Kind, detected.Builder, err = a.generateCompose(ctx, app, src, env, image)
		if err != nil {
			return nil, detected, err
		}
	}
	config, filled, err := a.readComposeConfig(ctx, app, src)
	if err != nil {
		return nil, detected, err
	}
	services, _ := filled["services"].(map[string]any)
	if len(services) == 0 {
		return nil, detected, errors.New("compose.yml has no services")
	}
	detected.Service = mainService(services)
	if detected.Service == "" {
		return nil, detected, errors.New("which service gets the traffic? Name it web")
	}
	detected.Port = servicePort(src, services[detected.Service])
	kept, _ := config["services"].(map[string]any)
	err = a.keepDataOutsideRelease(app, src, kept)
	if err != nil {
		return nil, detected, err
	}
	return config, detected, nil
}

func (a *apps) generateCompose(ctx context.Context, app, src string, env map[string]string, image string) (string, string, error) {
	if image != "" {
		return "image", "", os.WriteFile(filepath.Join(src, "compose.yml"), []byte(imageCompose(image, a.imagePort(ctx, image, src))), 0o644)
	}
	kind, err := generate(src, app)
	if err != nil {
		return kind, "", err
	}
	if kind != "railpack" {
		return kind, "", nil
	}
	builder, err := a.railpackPrepare(ctx, src, filepath.Dir(src), env)
	return kind, builder, err
}

func (a *apps) readComposeConfig(ctx context.Context, app, src string) (config, filled map[string]any, err error) {
	err = refuseIncludes(composePath(src))
	if err != nil {
		return nil, nil, err
	}
	config, err = a.composeConfig(ctx, app, src, "--no-interpolate")
	if err != nil {
		return nil, nil, err
	}
	err = checkSourceFiles(app, src, config)
	if err != nil {
		return nil, nil, err
	}
	filled, err = a.composeConfig(ctx, app, src, "--no-env-resolution")
	if err != nil {
		return nil, nil, err
	}
	mapLists(config)
	takePlaces(config, filled)
	return config, filled, nil
}

func (a *apps) composeConfig(ctx context.Context, app, src, mode string) (map[string]any, error) {
	args := []string{"compose", "-p", prefixed(app), "--project-directory", src, "-f", composePath(src)}
	args = append(args, a.envArgs(app, src)...)
	raw, err := a.output(ctx, "docker", append(args, "config", "--format", "json", mode)...)
	if err != nil {
		return nil, fmt.Errorf("compose.yml: %w", err)
	}
	var config map[string]any
	err = json.Unmarshal([]byte(raw), &config)
	if err != nil {
		return nil, fmt.Errorf("compose config: %w", err)
	}
	return config, nil
}

var placeKeys = []string{"image", "ports", "expose", "volumes", "user"}

var topParts = []string{"services", "networks", "volumes", "configs", "secrets"}

func takePlaces(config, filled map[string]any) {
	for key := range config {
		if _, ok := filled[key]; !ok {
			delete(config, key)
		}
	}
	for _, part := range topParts {
		entries, _ := config[part].(map[string]any)
		filledEntries, _ := filled[part].(map[string]any)
		for name := range entries {
			if _, ok := filledEntries[name]; !ok {
				delete(entries, name)
			}
		}
	}
	services, _ := config["services"].(map[string]any)
	filledServices, _ := filled["services"].(map[string]any)
	for name, item := range services {
		service, _ := item.(map[string]any)
		from, _ := filledServices[name].(map[string]any)
		copyKeys(service, from, placeKeys...)
		environment, _ := service["environment"].(map[string]any)
		fromEnvironment, _ := from["environment"].(map[string]any)
		if port, ok := fromEnvironment["PORT"]; ok && environment != nil {
			environment["PORT"] = port
		}
		build, _ := service["build"].(map[string]any)
		fromBuild, _ := from["build"].(map[string]any)
		if build != nil {
			copyKeys(build, fromBuild, "context", "dockerfile")
		}
	}
}

func copyKeys(to, from map[string]any, keys ...string) {
	for _, key := range keys {
		if value, ok := from[key]; ok {
			to[key] = value
		} else {
			delete(to, key)
		}
	}
}

func mapLists(config map[string]any) {
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		for _, key := range []string{"labels", "environment", "sysctls", "networks"} {
			if list, ok := service[key].([]any); ok {
				service[key] = listToMap(list)
			}
		}
	}
}

func listToMap(list []any) map[string]any {
	values := map[string]any{}
	for _, item := range list {
		key, value, found := strings.Cut(fmt.Sprint(item), "=")
		if found {
			values[key] = value
		} else {
			values[key] = nil
		}
	}
	return values
}

func (a *apps) keepDataOutsideRelease(app, src string, services map[string]any) error {
	volumesDir := filepath.Join(a.appDir(app), "volumes")
	for _, item := range services {
		service, _ := item.(map[string]any)
		mounts, _ := service["volumes"].([]any)
		for _, item := range mounts {
			mount, _ := item.(map[string]any)
			err := moveDataMount(mount, src, volumesDir)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func moveDataMount(mount map[string]any, src, volumesDir string) error {
	source, _ := mount["source"].(string)
	if mount["type"] != "bind" || !within(src, source) {
		return nil
	}
	_, err := os.Lstat(source)
	if err == nil {
		return nil
	}
	relative, _ := filepath.Rel(src, source)
	stable := filepath.Join(volumesDir, relative)
	err = os.MkdirAll(volumesDir, 0o755)
	if err != nil {
		return err
	}
	parent := resolved(existingParent(stable))
	if parent != resolved(volumesDir) && !within(resolved(volumesDir), parent) {
		return fmt.Errorf("the data folder %s leads out of the app, so the server refuses it", relative)
	}
	err = os.MkdirAll(stable, 0o755)
	if err != nil {
		return err
	}
	mount["source"] = stable
	return nil
}

func existingParent(path string) string {
	for {
		if _, err := os.Lstat(path); err == nil || path == filepath.Dir(path) {
			return path
		}
		path = filepath.Dir(path)
	}
}

func (a *apps) ownVolumes(ctx context.Context, release *release) {
	if os.Geteuid() != 0 {
		return
	}
	var config composeConfig
	body, err := os.ReadFile(release.composeJSON)
	if err != nil || json.Unmarshal(body, &config) != nil {
		return
	}
	app := release.start.App
	volumesDir := filepath.Join(a.appDir(app), "volumes")
	for name, service := range config.Services {
		folders := dataFolders(service, volumesDir)
		if len(folders) == 0 {
			continue
		}
		user := a.serviceUser(ctx, app, name, service)
		uid, gid, ok := numericUser(user)
		if !ok || uid == 0 {
			continue
		}
		for _, folder := range folders {
			handToUser(folder, user, uid, gid, release.logf)
		}
	}
}

func dataFolders(service composeService, volumesDir string) []string {
	folders := []string{}
	for _, mount := range service.Volumes {
		if mount.Type == "bind" && within(volumesDir, mount.Source) {
			folders = append(folders, mount.Source)
		}
	}
	return folders
}

func (a *apps) serviceUser(ctx context.Context, app, name string, service composeService) string {
	if service.User != "" {
		return service.User
	}
	image := service.Image
	if image == "" {
		image = prefixed(app) + "-" + name
	}
	user, _ := a.output(ctx, "docker", "image", "inspect", "-f", "{{.Config.User}}", image)
	return strings.TrimSpace(user)
}

func handToUser(folder, user string, uid, gid int, logf func(string, ...any)) {
	info, err := os.Stat(folder)
	if err != nil {
		return
	}
	owner, _ := info.Sys().(*syscall.Stat_t)
	if owner == nil || owner.Uid != 0 {
		return
	}
	err = os.Chown(folder, uid, gid)
	if err != nil {
		logf("cannot hand %s to user %s: %v", folder, user, err)
	}
}

func numericUser(user string) (int, int, bool) {
	name, group, found := strings.Cut(user, ":")
	uid, err := strconv.Atoi(name)
	if err != nil {
		return 0, 0, false
	}
	gid := uid
	if found {
		gid, err = strconv.Atoi(group)
		if err != nil {
			return 0, 0, false
		}
	}
	return uid, gid, true
}

func loadBase(release *release, dir string) error {
	var config map[string]any
	body, err := os.ReadFile(filepath.Join(dir, "base.json"))
	if err == nil {
		err = json.Unmarshal(body, &config)
	}
	if err != nil {
		return errors.New("the running release has no compose file to reuse: link the app's repo, then deploy the image again")
	}
	old, _ := readRelease(dir)
	detected := old.Detected
	detected.Databases = nil
	release.config = config
	release.detected = detected
	release.running = imagesIn(filepath.Join(dir, "compose.json"))
	return nil
}

func imagesIn(file string) map[string]string {
	var composed struct {
		Services map[string]struct {
			Image string `json:"image"`
		} `json:"services"`
	}
	body, _ := os.ReadFile(file)
	_ = json.Unmarshal(body, &composed)
	images := map[string]string{}
	for name, service := range composed.Services {
		images[name] = service.Image
	}
	return images
}

func finish(release *release) error {
	config, err := copyConfig(release.config)
	if err != nil {
		return err
	}
	detected := release.detected
	env := release.env
	madeByMoin := detected.Kind != "compose" || release.record != nil && release.record.Catalog != ""
	services, _ := config["services"].(map[string]any)
	for name, domains := range detected.ServiceDomains {
		if services[name] == nil {
			return fmt.Errorf("%s is for the service %s, which the compose file no longer has: %s", domains[0], name, appCommand(release.start.App, "domains", "rm", domains[0]))
		}
	}
	for name, item := range services {
		service, _ := item.(map[string]any)
		isMain := name == detected.Service
		setImage(release, name, service)
		if isMain && madeByMoin {
			service["env_file"] = []any{release.envFile}
		}
		if isMain && detected.Kind == "railpack" {
			railpackSecrets(config, service, env)
		}
		if service["restart"] == nil {
			service["restart"] = "unless-stopped"
		}
		if service["logging"] == nil {
			service["logging"] = logRotation()
		}
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(release.composeJSON, body, 0o600)
}

func logRotation() map[string]any {
	return map[string]any{"driver": "json-file", "options": map[string]any{"max-size": "10m", "max-file": "3"}}
}

func copyConfig(base map[string]any) (map[string]any, error) {
	body, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	var config map[string]any
	err = json.Unmarshal(body, &config)
	if err != nil {
		return nil, err
	}
	return config, nil
}

func setImage(release *release, name string, service map[string]any) {
	isMain := name == release.detected.Service
	switch {
	case isMain && release.start.Image != "":
		runImage(service, release.start.Image)
	case release.running[name] != "":
		runImage(service, release.running[name])
	case service["build"] != nil:
		service["image"] = fmt.Sprintf("%s-%s:%d", prefixed(release.start.App), name, release.start.Number)
	}
}

func runImage(service map[string]any, image string) {
	delete(service, "build")
	delete(service, "pull_policy")
	service["image"] = image
}

func escape(value string) string { return strings.ReplaceAll(value, "$", "$$") }

func builds(config map[string]any) bool {
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		if service, _ := item.(map[string]any); service["build"] != nil {
			return true
		}
	}
	return false
}

func composePath(src string) string {
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		path := filepath.Join(src, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func generate(src, app string) (string, error) {
	build := "build: ."
	kind := "dockerfile"
	if _, err := os.Stat(filepath.Join(src, "Dockerfile")); err != nil {
		goMod, err := os.ReadFile(filepath.Join(src, "go.mod"))
		if err != nil {
			return "railpack", os.WriteFile(filepath.Join(src, "compose.yml"), []byte(railpackCompose(app)), 0o644)
		}
		kind = "go"
		dockerfile := strings.TrimSuffix(goDockerfile(src, goMod), "\n")
		build = "build:\n      context: .\n      dockerfile_inline: |\n        " + strings.ReplaceAll(dockerfile, "\n", "\n        ")
	}
	port := exposedPort(src)
	if port == 0 {
		port = 8080
	}
	compose := fmt.Sprintf(`services:
  web:
    %s
    environment:
      PORT: "%d"
      DATA_DIR: /data
    volumes:
      - ./data:/data
`, build, port)
	return kind, os.WriteFile(filepath.Join(src, "compose.yml"), []byte(compose), 0o644)
}

func imageCompose(image string, port int) string {
	return fmt.Sprintf(`services:
  web:
    image: %q
    expose: ["%d"]
    environment:
      PORT: "%d"
      DATA_DIR: /data
    volumes:
      - ./data:/data
`, image, port, port)
}

func (a *apps) imagePort(ctx context.Context, image, src string) int {
	exposed, _ := a.output(ctx, "docker", "image", "inspect", "--format", "{{range $port, $_ := .Config.ExposedPorts}}{{println $port}}{{end}}", "--", image)
	for _, line := range strings.Fields(exposed) {
		number, kind, _ := strings.Cut(line, "/")
		if port, err := strconv.Atoi(number); err == nil && port > 0 && kind != "udp" {
			return port
		}
	}
	if port := exposedPort(src); port > 0 {
		return port
	}
	return 8080
}

var goVersionPattern = regexp.MustCompile(`(?m)^go (\d+\.\d+)`)

func goDockerfile(src string, goMod []byte) string {
	version := "1"
	if match := goVersionPattern.FindSubmatch(goMod); match != nil {
		version = string(match[1])
	}
	return fmt.Sprintf(`# Written by moin. Commit your own Dockerfile to change it.
FROM golang:%s-bookworm AS build
WORKDIR /src
COPY go.* ./
RUN go mod download
COPY . .
RUN go build -o /app %s

FROM debian:bookworm-slim
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /app /app
ENV PORT=8080
EXPOSE 8080
CMD ["/app"]
`, version, mainPackage(src))
}

func mainPackage(src string) string {
	if isMain(src) {
		return "."
	}
	if isMain(filepath.Join(src, "cmd", "server")) {
		return "./cmd/server"
	}
	entries, _ := os.ReadDir(filepath.Join(src, "cmd"))
	mains := []string{}
	for _, entry := range entries {
		if entry.IsDir() && isMain(filepath.Join(src, "cmd", entry.Name())) {
			mains = append(mains, "./cmd/"+entry.Name())
		}
	}
	if len(mains) == 1 {
		return mains[0]
	}
	return "."
}

var packageMainPattern = regexp.MustCompile(`(?m)^package main\b`)

func isMain(dir string) bool {
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err == nil && packageMainPattern.Match(body) {
			return true
		}
	}
	return false
}

var exposePattern = regexp.MustCompile(`(?mi)^\s*EXPOSE\s+(\d+)`)

func exposedPort(src string) int {
	body, err := os.ReadFile(filepath.Join(src, "Dockerfile"))
	if err != nil {
		return 0
	}
	match := exposePattern.FindSubmatch(body)
	if match == nil {
		return 0
	}
	port, _ := strconv.Atoi(string(match[1]))
	return port
}

func mainService(services map[string]any) string {
	if len(services) == 1 {
		for name := range services {
			return name
		}
	}
	built := []string{}
	for name, service := range services {
		if fields, _ := service.(map[string]any); fields["build"] != nil {
			built = append(built, name)
		}
	}
	if len(built) == 1 {
		return built[0]
	}
	if _, ok := services["web"]; ok {
		return "web"
	}
	return ""
}

func servicePort(src string, service any) int {
	fields, _ := service.(map[string]any)
	if ports, _ := fields["ports"].([]any); len(ports) > 0 {
		if port, _ := ports[0].(map[string]any); port != nil {
			if target, ok := port["target"].(float64); ok {
				return int(target)
			}
		}
	}
	if expose, _ := fields["expose"].([]any); len(expose) > 0 {
		port, _ := strconv.Atoi(strings.Split(fmt.Sprint(expose[0]), "/")[0])
		if port > 0 {
			return port
		}
	}
	if environment, _ := fields["environment"].(map[string]any); environment != nil {
		if port, err := strconv.Atoi(fmt.Sprint(environment["PORT"])); err == nil && port > 0 {
			return port
		}
	}
	if src != "" {
		if port := exposedPort(src); port > 0 {
			return port
		}
	}
	return 8080
}

type composeConfig struct {
	Services map[string]composeService `json:"services"`
	Volumes  map[string]struct {
		Name string `json:"name"`
	} `json:"volumes"`
}

type composeService struct {
	Image   string         `json:"image"`
	User    string         `json:"user"`
	Volumes []composeMount `json:"volumes"`
}

type composeMount struct {
	Type   string `json:"type"`
	Source string `json:"source"`
	Target string `json:"target"`
}
