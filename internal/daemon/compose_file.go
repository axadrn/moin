package daemon

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/protocol"
)

const proxyService = "proxy"

type Compose struct {
	App     string `json:"app"`
	Release int    `json:"release"`
	Compose string `json:"compose"`
}

func ComposeHere(dir, app string) (Compose, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Compose{}, err
	}
	release := a.current(app)
	file, err := a.composeFile(app, release)
	return Compose{App: app, Release: release, Compose: file}, err
}

func (a *apps) composeFile(app string, number int) (string, error) {
	dir := a.releaseDir(app, number)
	config, err := readJSON(filepath.Join(dir, "compose.json"))
	if err != nil {
		return "", err
	}
	base, _ := readJSON(filepath.Join(dir, "base.json"))
	release, _ := readRelease(dir)
	detected := release.Detected

	config["name"] = a.projectOf(app)
	services, _ := config["services"].(map[string]any)
	baseServices, _ := base["services"].(map[string]any)
	for name, item := range services {
		service, _ := item.(map[string]any)
		baseService, _ := baseServices[name].(map[string]any)
		image, _ := service["image"].(string)
		if tag, _ := baseService["image"].(string); tag != "" && image != detected.Image && strings.HasPrefix(image, project(app)+":") {
			service["image"] = tag
		}
		buildAgain(app, name, service, baseService, detected.Kind == "railpack")
	}
	if detected.Kind == "railpack" {
		delete(config, "secrets")
	}
	routes := exportRoutes(app, config, detected)
	config = takeAlong(config, a.serverPaths(app)).(map[string]any)
	held, err := a.secretIn(app, config)
	if err != nil {
		return "", err
	}
	if held != "" {
		return "", fmt.Errorf("it holds %s, so it stays on the server: deploy from source once to see it", held)
	}
	err = addProxy(app, config, routes)
	if err != nil {
		return "", err
	}
	tunnel := a.proxyMode != nil && a.proxyMode() == "tunnel"
	return writeComposeYAML(config, tunnel)
}

const minSecret = 6

func (a *apps) secretIn(app string, config map[string]any) (string, error) {
	secrets := map[string]string{}
	env, err := a.env(app)
	if err != nil {
		return "", err
	}
	for key, value := range env {
		if len(value) >= minSecret {
			secrets[value] = "the value of " + key
			secrets[escape(value)] = "the value of " + key
		}
	}
	if len(secrets) == 0 {
		return "", nil
	}
	scan, err := copyConfig(config)
	if err != nil {
		return "", err
	}
	services, _ := scan["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		for _, key := range placeKeys {
			delete(service, key)
		}
		environment, _ := service["environment"].(map[string]any)
		delete(environment, "PORT")
		build, _ := service["build"].(map[string]any)
		delete(build, "context")
		delete(build, "dockerfile")
	}
	held := ""
	sorted := slices.Sorted(maps.Keys(secrets))
	walkStrings(scan, func(text string) {
		for _, secret := range sorted {
			if held == "" && strings.Contains(text, secret) {
				held = secrets[secret]
			}
		}
	})
	return held, nil
}

func walkStrings(value any, see func(string)) {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			see(key)
			walkStrings(item, see)
		}
	case []any:
		for _, item := range value {
			walkStrings(item, see)
		}
	case string:
		see(value)
	}
}

func buildAgain(app, name string, service, baseService map[string]any, railpack bool) {
	image, _ := service["image"].(string)
	built := image == "" || strings.HasPrefix(image, project(app)+"-"+name+":")
	build, _ := service["build"].(map[string]any)
	if build == nil {
		build, _ = baseService["build"].(map[string]any)
	}
	if !built || build == nil || railpack {
		delete(service, "build")
		return
	}
	delete(service, "image")
	service["build"] = build
	args, _ := build["args"].(map[string]any)
	delete(args, "secrets-hash")
	if len(args) == 0 {
		delete(build, "args")
	}
}

func exportRoutes(app string, config map[string]any, detected protocol.Detected) []routes {
	detected.Instant = ""
	services, _ := config["services"].(map[string]any)
	projectName, _ := config["name"].(string)
	list := appRoutes(app, projectName, detected, services, nil)
	for _, item := range services {
		service, _ := item.(map[string]any)
		labels, _ := service["labels"].(map[string]any)
		for key := range labels {
			if strings.HasPrefix(key, "traefik.") {
				delete(labels, key)
			}
		}
	}
	return list
}

type serverPaths struct {
	source  *regexp.Regexp
	volumes string
	envFile string
}

func (a *apps) serverPaths(app string) serverPaths {
	releases := regexp.QuoteMeta(filepath.Join(a.appDir(app), "releases") + "/")
	return serverPaths{
		source:  regexp.MustCompile(`^` + releases + `[0-9]+/src(/|$)`),
		volumes: filepath.Join(a.appDir(app), "volumes"),
		envFile: a.envFile(app),
	}
}

func (paths serverPaths) path(value string) string {
	switch {
	case value == paths.envFile:
		return ".env"
	case paths.source.MatchString(value):
		return "." + strings.TrimSuffix(paths.source.ReplaceAllString(value, "/"), "/")
	case value == paths.volumes || strings.HasPrefix(value, paths.volumes+"/"):
		return "." + strings.TrimPrefix(value, paths.volumes)
	}
	return value
}

func takeAlong(value any, paths serverPaths) any {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			value[key] = takeAlong(item, paths)
		}
	case []any:
		for index, item := range value {
			value[index] = takeAlong(item, paths)
		}
	case string:
		return paths.path(value)
	case float64:
		if value == math.Trunc(value) && math.Abs(value) < 1<<53 {
			return int64(value)
		}
	}
	return value
}

func addProxy(app string, config map[string]any, routes []routes) error {
	if len(routes) == 0 {
		return nil
	}
	services, _ := config["services"].(map[string]any)
	networks := []any{}
	for _, item := range routes {
		service, _ := services[item.service].(map[string]any)
		if key := proxyNetworkOf(service); !slices.Contains(networks, any(key)) {
			networks = append(networks, key)
		}
	}
	name := proxyService
	if _, taken := services[name]; taken {
		name = proxyName
	}
	if _, taken := services[name]; taken {
		return fmt.Errorf("the app has services named %s and %s, so the proxy has no name: rename one", proxyService, proxyName)
	}
	body, err := routesYAML(routes)
	if err != nil {
		return err
	}
	configs, _ := config["configs"].(map[string]any)
	if configs == nil {
		configs = map[string]any{}
		config["configs"] = configs
	}
	configs[project(app)+"-routes"] = map[string]any{"content": escape(string(body))}
	command := []any{}
	for _, flag := range proxyFlags("direct", "") {
		command = append(command, flag)
	}
	services[name] = map[string]any{
		"image":    proxyImage,
		"command":  command,
		"ports":    []any{"80:80", "443:443"},
		"volumes":  []any{"./traefik:/data"},
		"configs":  []any{map[string]any{"source": project(app) + "-routes", "target": "/routes/" + app + ".yml"}},
		"networks": networks,
		"restart":  "unless-stopped",
	}
	return nil
}

var composeParts = []string{"name", "services", "networks", "volumes", "configs", "secrets"}

func writeComposeYAML(config map[string]any, tunnel bool) (string, error) {
	var out bytes.Buffer
	if tunnel {
		out.WriteString("# On the server, a Cloudflare Tunnel brings the traffic. Here the proxy takes ports 80 and 443.\n")
	}
	keys := []string{}
	for key := range config {
		if !slices.Contains(composeParts, key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range append(slices.Clone(composeParts), keys...) {
		value, ok := config[key]
		if !ok {
			continue
		}
		encoder := yaml.NewEncoder(&out)
		encoder.SetIndent(2)
		err := encoder.Encode(map[string]any{key: value})
		if err != nil {
			return "", err
		}
		err = encoder.Close()
		if err != nil {
			return "", err
		}
	}
	return out.String(), nil
}
