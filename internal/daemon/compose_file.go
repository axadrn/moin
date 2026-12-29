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

	"github.com/axadrn/moin/protocol"
	"gopkg.in/yaml.v3"
)

const proxyService = "proxy"

type Compose struct {
	App     string `json:"app"`
	Deploy  int    `json:"deploy"`
	Compose string `json:"compose"`
}

func ComposeOnServer(dir, app string) (Compose, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Compose{}, err
	}
	number := a.current(app)
	file, err := a.composeFile(app, number)
	return Compose{App: app, Deploy: number, Compose: file}, err
}

func (a *apps) composeFile(app string, number int) (string, error) {
	dir := a.deployDir(app, number)
	config, err := readJSON(filepath.Join(dir, "compose.json"))
	if err != nil {
		return "", err
	}
	base, _ := readJSON(filepath.Join(dir, "base.json"))
	saved, _ := readDeploy(dir)
	detected := saved.Detected

	config["name"] = app
	services, _ := config["services"].(map[string]any)
	baseServices, _ := base["services"].(map[string]any)
	for name, item := range services {
		service, _ := item.(map[string]any)
		baseService, _ := baseServices[name].(map[string]any)
		image, _ := service["image"].(string)
		if tag, _ := baseService["image"].(string); tag != "" && isPinnedImage(app, image) {
			service["image"] = tag
		}
		buildAgain(app, name, service, baseService, detected.Kind == protocol.BuildRailpack)
	}
	if detected.Kind == protocol.BuildRailpack {
		delete(config, "secrets")
	}
	detected.Instant = ""
	routes := appRoutes(app, detected, services, nil, nil)
	config = takeAlong(config, a.serverPaths(app)).(map[string]any)
	held, err := a.secretIn(app, config)
	if err != nil {
		return "", err
	}
	if held != "" {
		return "", fmt.Errorf("it holds %s, so it stays on the server", held)
	}
	err = addProxy(app, config, routes)
	if err != nil {
		return "", err
	}
	return writeComposeYAML(config, tunnelOn())
}

const minSecret = 6

func (a *apps) secretIn(app string, config map[string]any) (string, error) {
	secrets, err := a.envSecrets(app)
	if err != nil || len(secrets) == 0 {
		return "", err
	}
	scan, err := copyConfig(config)
	if err != nil {
		return "", err
	}
	stripIgnoredSecretFields(scan)
	held := ""
	sorted := slices.Sorted(maps.Keys(secrets))
	walkStrings(scan, func(text string) {
		if held == "" {
			held = firstSecretMatch(text, sorted, secrets)
		}
	})
	return held, nil
}

func (a *apps) envSecrets(app string) (map[string]string, error) {
	env, err := a.env(app)
	if err != nil {
		return nil, err
	}
	secrets := map[string]string{}
	for key, value := range env {
		if len(value) >= minSecret {
			secrets[value] = "the value of " + key
			secrets[escape(value)] = "the value of " + key
		}
	}
	return secrets, nil
}

func stripIgnoredSecretFields(scan map[string]any) {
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
}

func firstSecretMatch(text string, sorted []string, secrets map[string]string) string {
	for _, secret := range sorted {
		if strings.Contains(text, secret) {
			return secrets[secret]
		}
	}
	return ""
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
	built := image == "" || strings.HasPrefix(image, app+"-"+name+":")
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

type serverPaths struct {
	source  *regexp.Regexp
	volumes string
	envFile string
}

func (a *apps) serverPaths(app string) serverPaths {
	deploys := regexp.QuoteMeta(a.deploysDir(app) + "/")
	return serverPaths{
		source:  regexp.MustCompile(`^` + deploys + `[0-9]+/src(/|$)`),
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
	configs[app+"-routes"] = map[string]any{"content": escape(string(body))}
	command := []any{}
	for _, flag := range proxyFlags("direct", "") {
		command = append(command, flag)
	}
	services[name] = map[string]any{
		"image":    proxyImage,
		"command":  command,
		"ports":    []any{"80:80", "443:443"},
		"volumes":  []any{"./traefik:/data"},
		"configs":  []any{map[string]any{"source": app + "-routes", "target": "/routes/" + app + ".yml"}},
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
