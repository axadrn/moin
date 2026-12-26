package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var serviceKeys = []string{
	"image", "build", "command", "entrypoint", "environment", "env_file",
	"working_dir", "user", "healthcheck", "depends_on", "restart", "labels",
	"networks", "links", "ports", "expose", "volumes", "tmpfs", "configs",
	"secrets", "hostname", "extra_hosts", "dns", "dns_search", "ulimits",
	"init", "read_only", "tty", "stdin_open", "stop_grace_period",
	"stop_signal", "shm_size", "mem_limit", "mem_reservation",
	"memswap_limit", "cpus", "cpu_shares", "pids_limit", "deploy",
	"cap_drop", "security_opt", "sysctls", "platform", "pull_policy",
	"scale", "logging",
}

var buildKeys = []string{
	"context", "dockerfile", "dockerfile_inline", "args", "target",
	"secrets", "labels", "platforms", "shm_size", "extra_hosts", "pull",
	"no_cache",
}

var mountKeys = []string{
	"type", "source", "target", "read_only", "bind", "volume", "tmpfs",
	"consistency",
}

var topKeys = []string{
	"name", "services", "networks", "volumes", "configs", "secrets",
}

var timeFiles = []string{"/etc/localtime", "/etc/timezone"}

type appRoom struct {
	dataDir       string
	deploysDir    string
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

func (a *apps) checkCompose(d *deployRun) error {
	if d.server.ServerAccess {
		return nil
	}
	config, err := readJSON(d.composeJSON)
	if err != nil {
		return err
	}
	room := a.roomOf(d, config)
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

func (a *apps) roomOf(d *deployRun, config map[string]any) appRoom {
	app := d.start.App
	room := appRoom{
		dataDir:       resolved(filepath.Join(a.appDir(app), "volumes")),
		deploysDir:    resolved(a.deploysDir(app)),
		project:       d.start.App,
		envFile:       a.envFile(app),
		proxyNetworks: proxyNetworks(config, d.detected),
	}
	for _, folder := range d.server.Mounts {
		room.mounts = append(room.mounts, resolved(folder))
	}
	if current := a.current(app); current > 0 && current != d.start.Number {
		running, _ := readJSON(filepath.Join(a.deployDir(app, current), "compose.json"))
		room.writable = writableFolders(running)
	}
	room.writable = append(room.writable, writableFolders(config)...)
	return room
}

func (r appRoom) check(config map[string]any) string {
	if reason := onlyKeys(config, topKeys...); reason != "" {
		return reason
	}
	networks, _ := config["networks"].(map[string]any)
	for _, key := range sortedKeys(networks) {
		if reason := r.checkNetwork(key, networks[key]); reason != "" {
			return "network " + key + ": " + reason
		}
	}
	volumes, _ := config["volumes"].(map[string]any)
	for _, key := range sortedKeys(volumes) {
		if reason := r.checkVolume(key, volumes[key]); reason != "" {
			return "volume " + key + ": " + reason
		}
	}
	for _, kind := range []string{"configs", "secrets"} {
		if reason := checkSectionKeys(config, kind); reason != "" {
			return reason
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

func checkSectionKeys(config map[string]any, kind string) string {
	items, _ := config[kind].(map[string]any)
	for _, key := range sortedKeys(items) {
		if reason := onlyKeys(items[key], "name", "content", "environment", "labels"); reason != "" {
			return kind + " " + key + ": " + reason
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

func (r appRoom) checkVolume(key string, value any) string {
	volume, _ := value.(map[string]any)
	if reason := onlyKeys(volume, "name", "labels"); reason != "" {
		return reason
	}
	if name, _ := volume["name"].(string); name != "" && name != r.project+"_"+key {
		return "the name " + name + " is not the app's"
	}
	return ""
}

func (r appRoom) checkService(name string, service map[string]any) string {
	if reason := onlyKeys(service, serviceKeys...); reason != "" {
		return reason
	}
	if reason := r.checkServiceBuild(service); reason != "" {
		return reason
	}
	if reason := r.checkServiceEnvFiles(service); reason != "" {
		return reason
	}
	if reason := r.checkServiceMounts(service); reason != "" {
		return reason
	}
	if reason := checkServiceDeploy(service); reason != "" {
		return reason
	}
	if reason := checkServiceSecurityAndLogging(service); reason != "" {
		return reason
	}
	if reason := r.checkServiceNetworks(name, service); reason != "" {
		return reason
	}
	return checkServiceSysctls(service)
}

func (r appRoom) checkServiceBuild(service map[string]any) string {
	value, found := service["build"]
	if !found {
		return ""
	}
	build, ok := value.(map[string]any)
	if !ok {
		return "build is not in the shape compose writes"
	}
	if reason := r.checkBuild(build); reason != "" {
		return "build: " + reason
	}
	return ""
}

func (r appRoom) checkServiceEnvFiles(service map[string]any) string {
	files, ok := envFilePaths(service)
	if !ok {
		return "env_file is not a list of files"
	}
	for _, file := range files {
		if file != r.envFile && !r.inSource(resolved(file)) {
			return "env_file " + file + " is neither the app's env file nor in its source"
		}
	}
	return ""
}

func (r appRoom) checkServiceMounts(service map[string]any) string {
	mounts, _ := service["volumes"].([]any)
	for _, item := range mounts {
		mount, _ := item.(map[string]any)
		if reason := r.checkMount(mount); reason != "" {
			return reason
		}
	}
	return ""
}

func checkServiceDeploy(service map[string]any) string {
	deploy, _ := service["deploy"].(map[string]any)
	if reason := onlyKeys(deploy, "replicas", "resources", "restart_policy", "labels"); reason != "" {
		return "deploy: " + reason
	}
	resources, _ := deploy["resources"].(map[string]any)
	reservations, _ := resources["reservations"].(map[string]any)
	if devices, _ := reservations["devices"].([]any); len(devices) > 0 {
		return "deploy: devices of the server are not allowed"
	}
	return ""
}

func checkServiceSecurityAndLogging(service map[string]any) string {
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
	return ""
}

func (r appRoom) checkServiceNetworks(name string, service map[string]any) string {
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
		if strings.Contains(hostname, "$") {
			return "its hostname " + hostname + " uses a variable on " + key + ", which the proxy joins: change it"
		}
		if containerName(hostname) {
			return "its hostname " + hostname + " is a container's name on " + key + ", which the proxy joins: change it"
		}
	}
	return ""
}

func checkServiceSysctls(service map[string]any) string {
	sysctls, _ := service["sysctls"].(map[string]any)
	for _, key := range sortedKeys(sysctls) {
		if !strings.HasPrefix(key, "net.") {
			return "sysctl " + key + " is not allowed"
		}
	}
	return ""
}

func (r appRoom) checkBuild(build map[string]any) string {
	if reason := onlyKeys(build, buildKeys...); reason != "" {
		return reason
	}
	context, _ := build["context"].(string)
	if !r.inSource(resolved(context)) {
		return "the context " + context + " is not in the app's source"
	}
	if dockerfile, _ := build["dockerfile"].(string); dockerfile != "" {
		if !filepath.IsAbs(dockerfile) {
			dockerfile = filepath.Join(context, dockerfile)
		}
		if !within(r.deploysDir, resolved(dockerfile)) {
			return "the Dockerfile " + dockerfile + " is not in the app's deploy"
		}
	}
	return ""
}

func (r appRoom) checkMount(mount map[string]any) string {
	for _, key := range sortedKeys(mount) {
		if !slices.Contains(mountKeys, key) {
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
	if r.mountHasSymlink(source) {
		return "mounts " + source + ", which goes through a symlink"
	}
	for _, folder := range r.writable {
		if target != folder && within(folder, target) {
			return "mounts " + source + " inside " + folder + ", which a container can write"
		}
	}
	return ""
}

func (r appRoom) mountHasSymlink(source string) bool {
	if slices.Contains(strings.Split(source, string(filepath.Separator)), "..") {
		return true
	}
	clean := filepath.Clean(source)
	if ok, sym := symlinkBelowBase(clean, r.dataDir); ok {
		return sym
	}
	for _, folder := range r.mounts {
		if ok, sym := symlinkBelowBase(clean, folder); ok {
			return sym
		}
	}
	return true
}

func symlinkBelowBase(clean, base string) (matched, hasSymlink bool) {
	if base == "" {
		return false, false
	}
	base = filepath.Clean(base)
	prefix := matchingBasePrefix(clean, base)
	if prefix == "" {
		return false, false
	}
	rel, err := filepath.Rel(prefix, clean)
	if err != nil {
		return false, false
	}
	return true, hasSymlinkRel(prefix, rel)
}

func matchingBasePrefix(clean, base string) string {
	if within(base, clean) {
		return base
	}
	for cur := clean; ; cur = filepath.Dir(cur) {
		if resolved(cur) == base {
			return cur
		}
		if parent := filepath.Dir(cur); parent == cur {
			return ""
		}
	}
}

func hasSymlinkRel(root, rel string) bool {
	if rel == "." || rel == "" {
		return false
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

func (r appRoom) inData(path string) bool {
	return path != r.dataDir && within(r.dataDir, path)
}

func (r appRoom) inMounts(path string) bool {
	return slices.ContainsFunc(r.mounts, func(folder string) bool { return within(folder, path) })
}

func (r appRoom) inSource(path string) bool {
	relative, err := filepath.Rel(r.deploysDir, path)
	if err != nil || !within(r.deploysDir, path) {
		return false
	}
	number, rest, _ := strings.Cut(relative, string(filepath.Separator))
	return number != "" && (rest == "src" || strings.HasPrefix(rest, "src"+string(filepath.Separator)))
}

func writableFolders(config map[string]any) []string {
	var folders []string
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		folders = append(folders, serviceWritableFolders(service)...)
	}
	return folders
}

func serviceWritableFolders(service map[string]any) []string {
	var folders []string
	mounts, _ := service["volumes"].([]any)
	for _, item := range mounts {
		mount, _ := item.(map[string]any)
		if source, _ := mount["source"].(string); mount["type"] == "bind" && mount["read_only"] != true {
			folders = append(folders, resolved(source))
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
