package daemon

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

var serviceKeys = map[string]string{
	"image":             "which image runs",
	"build":             "checked: builds from the release's source",
	"command":           "what the container runs",
	"entrypoint":        "what the container runs",
	"environment":       "its env vars",
	"env_file":          "checked: the app's env file and files of its source",
	"working_dir":       "its folder inside the container",
	"user":              "the user inside the container",
	"healthcheck":       "how " + build.Name + " sees it is up",
	"depends_on":        "which services start first",
	"restart":           "start again after a crash",
	"labels":            "labels",
	"networks":          "the app's own networks",
	"links":             "other services of the app",
	"ports":             "ports it opens",
	"expose":            "ports for the app's other services",
	"volumes":           "checked: its data folders and named volumes",
	"tmpfs":             "folders in memory",
	"configs":           "the app's configs",
	"secrets":           "the app's secrets",
	"hostname":          "its name in the app's network",
	"extra_hosts":       "extra names in its /etc/hosts",
	"dns":               "its DNS servers",
	"dns_search":        "its DNS search domains",
	"ulimits":           "limits such as open files",
	"init":              "a small init that reaps processes",
	"read_only":         "a read-only root file system",
	"tty":               "a terminal",
	"stdin_open":        "an open stdin",
	"stop_grace_period": "how long it may take to stop",
	"stop_signal":       "the signal that stops it",
	"shm_size":          "the size of /dev/shm",
	"mem_limit":         "memory limit",
	"mem_reservation":   "memory reservation",
	"memswap_limit":     "memory and swap limit",
	"cpus":              "CPU limit",
	"cpu_shares":        "CPU weight",
	"pids_limit":        "process limit",
	"deploy":            "checked: replicas and resource limits",
	"cap_drop":          "fewer powers, never more",
	"security_opt":      "checked: only no-new-privileges",
	"sysctls":           "checked: only the container's own net.* settings",
	"platform":          "which CPU the image is for",
	"pull_policy":       "when to pull the image",
	"scale":             "how many containers",
	"logging":           "checked: only the json-file and local drivers, on the server's disk",
}

var buildKeys = map[string]string{
	"context":           "checked: a folder of the release's source",
	"dockerfile":        "checked: a file of the release, such as Railpack's plan",
	"dockerfile_inline": "a Dockerfile written in the compose file",
	"args":              "build arguments",
	"target":            "the stage to build",
	"secrets":           "the app's secrets, for the build",
	"labels":            "labels of the image",
	"platforms":         "which CPUs to build for",
	"shm_size":          "the size of /dev/shm",
	"extra_hosts":       "extra names in /etc/hosts",
	"pull":              "pull the base image",
	"no_cache":          "build without the cache",
}

var mountKeys = map[string]string{
	"type":        "checked: bind, volume or tmpfs",
	"source":      "checked: a data folder, the release's source or a volume of the app",
	"target":      "where the container sees it",
	"read_only":   "read-only",
	"bind":        "checked: only create_host_path and selinux",
	"volume":      "nocopy and subpath",
	"tmpfs":       "size and mode",
	"consistency": "a hint for Docker Desktop",
}

var topKeys = map[string]string{
	"name":     "the project's name",
	"services": "the services",
	"networks": "checked: the app's own networks",
	"volumes":  "checked: the app's own named volumes",
	"configs":  "checked: written in the compose file or from env",
	"secrets":  "checked: written in the compose file or from env",
}

var timeFiles = []string{"/etc/localtime", "/etc/timezone"}

type appRoom struct {
	dataDir       string
	releasesDir   string
	volumes       []string
	project       string
	envFile       string
	mounts        []string
	writable      []string
	proxyNetworks []string
}

var containerLike = regexp.MustCompile(`-[0-9]+$`)

func containerName(name string) bool {
	return name == proxyName || name == tunnelName || containerLike.MatchString(name)
}

const beyondTheApp = "this reaches beyond the app, so the server refuses it"

const notAppFolder = "which is not a folder of the app"

func (a *apps) checkCompose(release *release) error {
	if release.server.ServerAccess {
		return nil
	}
	config, err := readJSON(release.composeJSON)
	if err != nil {
		return err
	}
	room := a.roomOf(release, config)
	if reason := room.check(config); reason != "" {
		return refusedCompose(reason)
	}
	return nil
}

func refusedCompose(reason string) error {
	allow := "Allow it with server_access: true in " + ConfigFile()
	if strings.Contains(reason, notAppFolder) {
		allow = "Allow the folder with mounts: <folder> in " + ConfigFile() + ", or everything with server_access: true"
	}
	return fmt.Errorf("%s: %s. %s", reason, beyondTheApp, allow)
}

func (a *apps) roomOf(release *release, config map[string]any) appRoom {
	app := release.start.App
	room := appRoom{
		dataDir:       resolved(filepath.Join(a.appDir(app), "volumes")),
		releasesDir:   resolved(filepath.Join(a.appDir(app), "releases")),
		volumes:       a.volumeNames(app),
		project:       release.start.App,
		envFile:       a.envFile(app),
		proxyNetworks: proxyNetworks(config, release.detected),
	}
	for _, folder := range release.server.Mounts {
		room.mounts = append(room.mounts, resolved(folder))
	}
	if current := a.current(app); current > 0 && current != release.start.Number {
		running, _ := readJSON(filepath.Join(a.releaseDir(app, current), "compose.json"))
		room.writable = writableFolders(running)
	}
	room.writable = append(room.writable, writableFolders(config)...)
	return room
}

func (r appRoom) check(config map[string]any) string {
	for _, key := range sortedKeys(config) {
		if _, ok := topKeys[key]; !ok && !strings.HasPrefix(key, "x-") {
			return key + " is not allowed"
		}
	}
	networks, _ := config["networks"].(map[string]any)
	for _, key := range sortedKeys(networks) {
		if reason := r.checkNetwork(key, networks[key]); reason != "" {
			return "network " + key + ": " + reason
		}
	}
	volumes, _ := config["volumes"].(map[string]any)
	for _, key := range sortedKeys(volumes) {
		if reason := r.checkVolume(volumes[key]); reason != "" {
			return "volume " + key + ": " + reason
		}
	}
	for _, kind := range []string{"configs", "secrets"} {
		items, _ := config[kind].(map[string]any)
		for _, key := range sortedKeys(items) {
			if reason := onlyKeys(items[key], "name", "content", "environment", "labels"); reason != "" {
				return kind + " " + key + ": " + reason
			}
		}
	}
	services, _ := config["services"].(map[string]any)
	for _, name := range sortedKeys(services) {
		service, _ := services[name].(map[string]any)
		if reason := r.checkService(name, service); reason != "" {
			return "service " + name + ": " + reason
		}
	}
	return ""
}

func (r appRoom) checkNetwork(key string, value any) string {
	network, _ := value.(map[string]any)
	name, _ := network["name"].(string)
	if reason := onlyKeys(network, "name", "external", "driver", "internal", "attachable", "labels", "enable_ipv6", "ipam"); reason != "" {
		return reason
	}
	if ipam, _ := network["ipam"].(map[string]any); len(ipam) > 0 {
		return "ipam is not allowed"
	}
	if network["driver"] != nil && network["driver"] != "bridge" {
		return fmt.Sprintf("driver %v", network["driver"])
	}
	if labels, _ := network["labels"].(map[string]any); labels[labelNetwork] != nil {
		return "the label " + labelNetwork + " is " + ourName + "'s: leave it out"
	}
	if name == proxyNetwork {
		return "the proxy's network is the proxy's alone: leave it out, the proxy joins the app's network by itself"
	}
	if network["external"] == true {
		return "joins " + name + ", which is not the app's"
	}
	if name != r.project+"_"+key {
		return "the name " + name + " is not the app's"
	}
	return ""
}

func (r appRoom) checkVolume(value any) string {
	volume, _ := value.(map[string]any)
	if reason := onlyKeys(volume, "name", "labels"); reason != "" {
		return reason
	}
	if name, _ := volume["name"].(string); !slices.Contains(r.volumes, name) {
		return "the name " + name + " is not the app's"
	}
	return ""
}

func (r appRoom) checkService(name string, service map[string]any) string {
	for _, key := range sortedKeys(service) {
		if _, ok := serviceKeys[key]; !ok && !strings.HasPrefix(key, "x-") {
			return key + " is not allowed"
		}
	}
	if value, found := service["build"]; found {
		build, ok := value.(map[string]any)
		if !ok {
			return "build is not in the shape compose writes"
		}
		if reason := r.checkBuild(build); reason != "" {
			return "build: " + reason
		}
	}
	files, ok := envFilePaths(service)
	if !ok {
		return "env_file is not a list of files"
	}
	for _, file := range files {
		if file != r.envFile && !r.inSource(resolved(file)) {
			return "env_file " + file + " is neither the app's env file nor in its source"
		}
	}
	mounts, _ := service["volumes"].([]any)
	for _, item := range mounts {
		mount, _ := item.(map[string]any)
		if reason := r.checkMount(mount); reason != "" {
			return reason
		}
	}
	deploy, _ := service["deploy"].(map[string]any)
	if reason := onlyKeys(deploy, "replicas", "resources", "restart_policy", "labels"); reason != "" {
		return "deploy: " + reason
	}
	resources, _ := deploy["resources"].(map[string]any)
	reservations, _ := resources["reservations"].(map[string]any)
	if devices, _ := reservations["devices"].([]any); len(devices) > 0 {
		return "deploy: devices of the server are not allowed"
	}
	options, _ := service["security_opt"].([]any)
	for _, item := range options {
		if option, _ := item.(string); option != "no-new-privileges" && option != "no-new-privileges:true" {
			return "security_opt " + option + " is not allowed"
		}
	}
	logging, _ := service["logging"].(map[string]any)
	if reason := onlyKeys(logging, "driver", "options"); reason != "" {
		return "logging: " + reason
	}
	if driver := logging["driver"]; driver != nil && driver != "json-file" && driver != "local" {
		return fmt.Sprintf("logging driver %v is not allowed", driver)
	}
	networks, _ := service["networks"].(map[string]any)
	hostname, _ := service["hostname"].(string)
	for _, key := range serviceNetworks(service) {
		if !slices.Contains(r.proxyNetworks, key) {
			continue
		}
		setting, _ := networks[key].(map[string]any)
		if _, found := setting["aliases"]; found {
			return "networks " + key + ": aliases are not allowed on a network the proxy joins"
		}
		if containerName(name) {
			return "its name " + name + " is a container's name on " + key + ", which the proxy joins: rename the service"
		}
		if containerName(hostname) {
			return "its hostname " + hostname + " is a container's name on " + key + ", which the proxy joins: change it"
		}
	}
	sysctls, _ := service["sysctls"].(map[string]any)
	for _, key := range sortedKeys(sysctls) {
		if !strings.HasPrefix(key, "net.") {
			return "sysctl " + key + " is not allowed"
		}
	}
	return ""
}

func (r appRoom) checkBuild(build map[string]any) string {
	for _, key := range sortedKeys(build) {
		if _, ok := buildKeys[key]; !ok && !strings.HasPrefix(key, "x-") {
			return key + " is not allowed"
		}
	}
	context, _ := build["context"].(string)
	if !r.inSource(resolved(context)) {
		return "the context " + context + " is not in the app's source"
	}
	if dockerfile, _ := build["dockerfile"].(string); dockerfile != "" {
		if !filepath.IsAbs(dockerfile) {
			dockerfile = filepath.Join(context, dockerfile)
		}
		if !within(r.releasesDir, resolved(dockerfile)) {
			return "the Dockerfile " + dockerfile + " is not in the app's release"
		}
	}
	return ""
}

func (r appRoom) checkMount(mount map[string]any) string {
	for _, key := range sortedKeys(mount) {
		if _, ok := mountKeys[key]; !ok {
			return "mount option " + key + " is not allowed"
		}
	}
	if mount["type"] == "volume" || mount["type"] == "tmpfs" {
		return ""
	}
	if mount["type"] != "bind" {
		return fmt.Sprintf("a mount of type %v is not allowed", mount["type"])
	}
	if reason := onlyKeys(mount["bind"], "create_host_path", "selinux"); reason != "" {
		return "bind: " + reason
	}
	source, _ := mount["source"].(string)
	readOnly := mount["read_only"] == true
	if slices.Contains(timeFiles, source) && readOnly {
		return ""
	}
	target, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "mounts " + source + ", which is not there"
	}
	if r.inSource(target) {
		if !readOnly {
			return "mounts " + source + " of the source writable: mount it read-only, like ./config:/config:ro, and keep data in ./data"
		}
		return ""
	}
	if !r.inData(target) && !r.inMounts(target) {
		return "mounts " + source + ", " + notAppFolder
	}
	for _, folder := range r.writable {
		if target != folder && within(folder, target) {
			return "mounts " + source + " inside " + folder + ", which a container can write"
		}
	}
	return ""
}

func (r appRoom) inData(path string) bool {
	return path != r.dataDir && within(r.dataDir, path)
}

func (r appRoom) inMounts(path string) bool {
	return slices.ContainsFunc(r.mounts, func(folder string) bool { return within(folder, path) })
}

func (r appRoom) inSource(path string) bool {
	relative, err := filepath.Rel(r.releasesDir, path)
	if err != nil || !within(r.releasesDir, path) {
		return false
	}
	release, rest, _ := strings.Cut(relative, string(filepath.Separator))
	return release != "" && (rest == "src" || strings.HasPrefix(rest, "src"+string(filepath.Separator)))
}

func writableFolders(config map[string]any) []string {
	var folders []string
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		mounts, _ := service["volumes"].([]any)
		for _, item := range mounts {
			mount, _ := item.(map[string]any)
			if source, _ := mount["source"].(string); mount["type"] == "bind" && mount["read_only"] != true {
				folders = append(folders, resolved(source))
			}
		}
	}
	return folders
}

func onlyKeys(value any, keys ...string) string {
	settings, _ := value.(map[string]any)
	for _, key := range sortedKeys(settings) {
		if !slices.Contains(keys, key) && !strings.HasPrefix(key, "x-") {
			return key + " is not allowed"
		}
	}
	return ""
}

func sortedKeys(settings map[string]any) []string {
	return slices.Sorted(maps.Keys(settings))
}

func resolved(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return path
}

func readJSON(file string) (map[string]any, error) {
	body, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var config map[string]any
	return config, json.Unmarshal(body, &config)
}
