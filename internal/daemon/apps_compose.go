package daemon

import (
	"cmp"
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

type appSource struct {
	app      string
	src      string
	manifest protocol.Manifest
	commit   string
	tag      string
	file     string
	folder   string
}

func (a *apps) resolve(ctx context.Context, from appSource) (map[string]any, protocol.Detected, error) {
	manifest := from.manifest
	detected := protocol.Detected{Kind: manifest.Kind(), File: manifest.SourceFile(), Volumes: manifest.Volumes, Image: manifest.ImageOf(from.commit, from.tag)}
	if file := manifest.SourceFile(); file != "" {
		if err := checkBuildFile(from.src, file); err != nil {
			return nil, detected, err
		}
	}
	from.file = filepath.Join(from.src, manifest.SourceFile())
	from.folder = filepath.Dir(from.file)
	if manifest.Kind() != protocol.BuildCompose {
		from.file, from.folder = filepath.Join(filepath.Dir(from.src), "generated.json"), from.src
		builder, err := a.generateCompose(ctx, from)
		if err != nil {
			return nil, detected, err
		}
		detected.Builder = builder
	}
	config, filled, err := a.readComposeConfig(ctx, from)
	if err != nil {
		return nil, detected, err
	}
	services, _ := filled["services"].(map[string]any)
	if len(services) == 0 {
		return nil, detected, fmt.Errorf("%s has no services", manifest.SourceFile())
	}
	detected.Service = mainService(services)
	if detected.Service == "" {
		return nil, detected, fmt.Errorf("%s: which service gets the traffic? Name it web", manifest.SourceFile())
	}
	detected.Port = servicePort(services[detected.Service])
	kept, _ := config["services"].(map[string]any)
	if err := a.keepDataOutsideDeploy(from.app, from.src, kept); err != nil {
		return nil, detected, err
	}
	return config, detected, nil
}

func checkBuildFile(src, name string) error {
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s is not in the deployed commit", name)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", name)
	}
	return nil
}

func (a *apps) generateCompose(ctx context.Context, from appSource) (builder string, err error) {
	manifest, port := from.manifest, railpackPort
	service, named := map[string]any{}, map[string]any{}
	switch manifest.Kind() {
	case protocol.BuildRailpack:
		env, err := a.env(from.app)
		if err != nil {
			return "", err
		}
		if builder, err = a.railpackPrepare(ctx, from.src, filepath.Dir(from.src), env); err != nil {
			return "", err
		}
		service["build"] = railpackBuild(from.app)
	case protocol.BuildDockerfile:
		port = cmp.Or(exposedPort(filepath.Join(from.src, manifest.From.Value)), defaultPort)
		service["build"] = map[string]any{"context": ".", "dockerfile": manifest.From.Value}
	case protocol.BuildImage:
		image := manifest.ImageOf(from.commit, from.tag)
		if _, err := pullImage(ctx, image); err != nil {
			return "", fmt.Errorf("pull %s: %w", image, err)
		}
		port = a.imagePort(ctx, image)
		service["image"] = image
	}
	service["environment"] = map[string]any{"PORT": strconv.Itoa(port)}
	service["volumes"] = manifest.Volumes
	for _, volume := range manifest.Volumes {
		if name := protocol.VolumeName(volume); name != "" {
			named[name] = nil
		}
	}
	return builder, saveJSON(from.file, map[string]any{"services": map[string]any{"web": service}, "volumes": named})
}

func (a *apps) readComposeConfig(ctx context.Context, from appSource) (config, filled map[string]any, err error) {
	name := cmp.Or(from.manifest.SourceFile(), manifestFileName())
	if err := refuseIncludes(from.file, name); err != nil {
		return nil, nil, err
	}
	config, err = a.composeConfig(ctx, from, name, "--no-interpolate")
	if err != nil {
		return nil, nil, err
	}
	if err := checkSourceFiles(from.app, from.src, config); err != nil {
		return nil, nil, err
	}
	placeholders := a.useServerEnv(from.app, from.src, config)
	if err := a.checkVariables(from, name, config); err != nil {
		return nil, nil, err
	}
	defer func() {
		for _, file := range placeholders {
			os.Remove(file)
		}
	}()
	if err := writeEmpty(placeholders); err != nil {
		return nil, nil, err
	}
	filled, err = a.composeConfig(ctx, from, name, "--no-env-resolution")
	if err != nil {
		return nil, nil, err
	}
	mapLists(config)
	takePlaces(config, filled)
	return config, filled, nil
}

func (a *apps) composeConfig(ctx context.Context, from appSource, name, mode string) (map[string]any, error) {
	args := []string{"compose", "-p", from.app, "--project-directory", from.folder, "-f", from.file}
	args = append(args, a.envArgs(from.app, filepath.Dir(from.src))...)
	raw, err := a.output(ctx, "docker", append(args, "config", "--format", "json", mode)...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil, fmt.Errorf("compose config: %w", err)
	}
	return config, nil
}

var placeKeys = []string{"image", "ports", "expose", "volumes", "user"}

var topParts = []string{"services", "networks", "volumes", "configs", "secrets"}

func takePlaces(config, filled map[string]any) {
	pruneMissingKeys(config, filled)
	for _, part := range topParts {
		entries, _ := config[part].(map[string]any)
		filledEntries, _ := filled[part].(map[string]any)
		pruneMissingKeys(entries, filledEntries)
	}
	services, _ := config["services"].(map[string]any)
	filledServices, _ := filled["services"].(map[string]any)
	for name, item := range services {
		service, _ := item.(map[string]any)
		from, _ := filledServices[name].(map[string]any)
		copyServicePlaces(service, from)
	}
}

func pruneMissingKeys(dst, src map[string]any) {
	for key := range dst {
		if _, ok := src[key]; !ok {
			delete(dst, key)
		}
	}
}

func copyServicePlaces(service, from map[string]any) {
	copyKeys(service, from, placeKeys...)
	if hostname, ok := from["hostname"]; ok {
		service["hostname"] = hostname
	}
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
		mapServiceLists(service)
	}
}

func mapServiceLists(service map[string]any) {
	for _, key := range []string{"labels", "environment", "sysctls", "networks"} {
		if list, ok := service[key].([]any); ok {
			service[key] = listToMap(list)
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

func (a *apps) keepDataOutsideDeploy(app, src string, services map[string]any) error {
	volumesDir := filepath.Join(a.appDir(app), "volumes")
	for _, item := range services {
		service, _ := item.(map[string]any)
		if err := keepServiceDataOutsideDeploy(service, src, volumesDir); err != nil {
			return err
		}
	}
	return nil
}

func keepServiceDataOutsideDeploy(service map[string]any, src, volumesDir string) error {
	mounts, _ := service["volumes"].([]any)
	for _, item := range mounts {
		mount, _ := item.(map[string]any)
		if err := moveDataMount(mount, src, volumesDir); err != nil {
			return err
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

func (a *apps) ownVolumes(ctx context.Context, d *deployRun) {
	if os.Geteuid() != 0 {
		return
	}
	var config composeConfig
	body, err := os.ReadFile(d.composeJSON)
	if err != nil || json.Unmarshal(body, &config) != nil {
		return
	}
	app := d.start.App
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
			handToUser(folder, user, uid, gid, d.logf)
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
		image = app + "-" + name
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

func loadBase(d *deployRun, dir string) error {
	var config map[string]any
	body, err := os.ReadFile(filepath.Join(dir, "base.json"))
	if err == nil {
		err = json.Unmarshal(body, &config)
	}
	if err != nil {
		return errors.New("the live version has no compose file to reuse: deploy the app again")
	}
	old, _ := readDeploy(dir)
	detected := old.Detected
	detected.Databases = nil
	d.config = config
	d.detected = detected
	d.running = imagesIn(filepath.Join(dir, "compose.json"))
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

func finish(d *deployRun) error {
	config, err := copyConfig(d.config)
	if err != nil {
		return err
	}
	detected := d.detected
	env := d.env
	madeByMoin := detected.Kind != protocol.BuildCompose
	services, _ := config["services"].(map[string]any)
	for name, domains := range detected.ServiceDomains {
		if services[name] == nil {
			d.logf("%s not served: v%d has no service %s", strings.Join(domains, ", "), d.start.Number, name)
			delete(detected.ServiceDomains, name)
		}
	}
	for name, item := range services {
		service, _ := item.(map[string]any)
		isMain := name == detected.Service
		setImage(d, name, service)
		if madeByMoin && isMain {
			attachEnvFile(service, d.envFile)
		}
		if isMain && detected.Kind == protocol.BuildRailpack {
			railpackSecrets(config, service, env)
		}
		if service["restart"] == nil {
			service["restart"] = "unless-stopped"
		}
		if service["logging"] == nil {
			service["logging"] = map[string]any{"driver": "json-file", "options": map[string]any{"max-size": "10m", "max-file": "3"}}
		}
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(d.composeJSON, body, 0o600)
}

func attachEnvFile(service map[string]any, envFile string) {
	existing, _ := service["env_file"].([]any)
	for _, item := range existing {
		if path, ok := envFilePath(item); ok && path == envFile {
			return
		}
	}
	service["env_file"] = append(existing, envFile)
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

func setImage(d *deployRun, name string, service map[string]any) {
	switch {
	case d.running[name] != "":
		runImage(service, d.running[name])
	case service["build"] != nil:
		service["image"] = fmt.Sprintf("%s-%s:%d", d.start.App, name, d.start.Number)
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

const defaultPort = 8080

func (a *apps) imagePort(ctx context.Context, image string) int {
	exposed, _ := a.output(ctx, "docker", "image", "inspect", "--format", "{{range $port, $_ := .Config.ExposedPorts}}{{println $port}}{{end}}", "--", image)
	for _, line := range strings.Fields(exposed) {
		number, kind, _ := strings.Cut(line, "/")
		if port, err := strconv.Atoi(number); err == nil && port > 0 && kind != "udp" {
			return port
		}
	}
	return defaultPort
}

var exposePattern = regexp.MustCompile(`(?mi)^\s*EXPOSE\s+(\d+)`)

func exposedPort(dockerfile string) int {
	body, err := os.ReadFile(dockerfile)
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

func servicePort(service any) int {
	fields, _ := service.(map[string]any)
	if port := firstPortTarget(fields); port > 0 {
		return port
	}
	if expose, _ := fields["expose"].([]any); len(expose) > 0 {
		if port, _ := strconv.Atoi(strings.Split(fmt.Sprint(expose[0]), "/")[0]); port > 0 {
			return port
		}
	}
	if environment, _ := fields["environment"].(map[string]any); environment != nil {
		if port, err := strconv.Atoi(fmt.Sprint(environment["PORT"])); err == nil && port > 0 {
			return port
		}
	}
	return cmp.Or(exposedPort(serviceDockerfile(fields)), defaultPort)
}

func serviceDockerfile(service map[string]any) string {
	build, _ := service["build"].(map[string]any)
	folder, _ := build["context"].(string)
	name, _ := build["dockerfile"].(string)
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(folder, cmp.Or(name, "Dockerfile"))
}

func firstPortTarget(fields map[string]any) int {
	ports, _ := fields["ports"].([]any)
	if len(ports) == 0 {
		return 0
	}
	port, _ := ports[0].(map[string]any)
	target, _ := port["target"].(float64)
	return int(target)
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
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only,omitempty"`
}
