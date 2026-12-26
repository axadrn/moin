package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppRoom(t *testing.T) {
	appDir := t.TempDir()
	data := filepath.Join(appDir, "volumes", "data")
	src := filepath.Join(appDir, "deploys", "2", "src")
	for _, dir := range []string{data, src, filepath.Join(appDir, "volumes", "data", "db")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "nginx.conf"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", filepath.Join(data, "link")); err != nil {
		t.Fatal(err)
	}
	box := appRoom{
		dataDir:       filepath.Join(appDir, "volumes"),
		deploysDir:    filepath.Join(appDir, "deploys"),
		project:       "web",
		proxyNetworks: []string{"default"},
	}
	service := func(settings map[string]any) map[string]any {
		return map[string]any{"services": map[string]any{"web": settings}}
	}
	bind := func(source string, readOnly bool) map[string]any {
		return service(map[string]any{"image": "nginx", "volumes": []any{
			map[string]any{"type": "bind", "source": source, "target": "/x", "read_only": readOnly},
		}})
	}
	for _, test := range []struct {
		name   string
		config map[string]any
		want   string
	}{
		{"plain app", service(map[string]any{
			"image": "nginx", "environment": map[string]any{"A": "1"}, "restart": "unless-stopped",
			"healthcheck": map[string]any{"test": []any{"CMD", "true"}}, "networks": map[string]any{"default": nil},
			"security_opt": []any{"no-new-privileges:true"}, "cap_drop": []any{"ALL"}, "x-note": "mine",
		}), ""},
		{"data folder", bind(data, false), ""},
		{"file of the source", bind(filepath.Join(src, "nginx.conf"), true), ""},
		{"time zone read-only", bind("/etc/localtime", true), ""},
		{"named volume", map[string]any{
			"services": map[string]any{"web": map[string]any{"image": "nginx", "volumes": []any{
				map[string]any{"type": "volume", "source": "cache", "target": "/cache"},
			}}},
			"volumes": map[string]any{"cache": map[string]any{"name": "web_cache"}},
		}, ""},
		{"app networks", map[string]any{"services": map[string]any{"web": map[string]any{"image": "nginx"}},
			"networks": map[string]any{
				"default": map[string]any{"name": "web_default"},
				"back":    map[string]any{"name": "web_back", "internal": true},
			}}, ""},
		{"build from the source", service(map[string]any{"build": map[string]any{
			"context": src, "dockerfile": "../railpack-plan.json", "args": map[string]any{"A": "1"},
		}}), ""},
		{"own log rotation", service(map[string]any{"logging": map[string]any{"driver": "local", "options": map[string]any{"max-size": "50m"}}}), ""},
		{"secret from env", map[string]any{"services": map[string]any{"web": map[string]any{"image": "nginx"}},
			"secrets": map[string]any{"token": map[string]any{"environment": "TOKEN"}}}, ""},

		{"privileged", service(map[string]any{"image": "nginx", "privileged": true}), "privileged is not allowed"},
		{"cap_add", service(map[string]any{"cap_add": []any{"SYS_ADMIN"}}), "cap_add is not allowed"},
		{"devices", service(map[string]any{"devices": []any{"/dev/sda"}}), "devices is not allowed"},
		{"device rules", service(map[string]any{"device_cgroup_rules": []any{"b *:* rwm"}}), "device_cgroup_rules is not allowed"},
		{"host network", service(map[string]any{"network_mode": "host"}), "network_mode is not allowed"},
		{"another container's mounts", service(map[string]any{"volumes_from": []any{"container:moin-traefik"}}), "volumes_from is not allowed"},
		{"hook", service(map[string]any{"post_start": []any{map[string]any{"privileged": true}}}), "post_start is not allowed"},
		{"label file", service(map[string]any{"label_file": []any{"/etc/shadow"}}), "label_file is not allowed"},
		{"seccomp off", service(map[string]any{"security_opt": []any{"seccomp=unconfined"}}), "security_opt seccomp=unconfined"},
		{"kernel sysctl", service(map[string]any{"sysctls": map[string]any{"kernel.core_pattern": "x"}}), "sysctl kernel.core_pattern"},
		{"gpu", service(map[string]any{"deploy": map[string]any{"resources": map[string]any{"reservations": map[string]any{"devices": []any{map[string]any{}}}}}}), "devices of the server"},
		{"logs off the server", service(map[string]any{"logging": map[string]any{"driver": "syslog", "options": map[string]any{"syslog-address": "udp://203.0.113.7:514"}}}), "logging driver syslog is not allowed"},
		{"unknown top key", map[string]any{"include": []any{"x"}}, "include is not allowed"},

		{"docker socket", bind("/var/run/docker.sock", false), "mounts /var/run/docker.sock, which is not a folder of the app"},
		{"root", bind("/", true), "mounts /, which is not a folder of the app"},
		{"time zone writable", bind("/etc/localtime", false), "mounts /etc/localtime, which is not a folder"},
		{"the app folder", bind(appDir, false), "which is not a folder of the app"},
		{"all data folders", bind(filepath.Join(appDir, "volumes"), false), "which is not a folder of the app"},
		{"a deploy with its compose file", bind(filepath.Join(appDir, "deploys", "2"), false), "which is not a folder of the app"},
		{"link to the disk", bind(filepath.Join(data, "link"), false), "which is not a folder of the app"},
		{"source writable", bind(filepath.Join(src, "nginx.conf"), false), "of the source writable"},
		{"bind propagation", service(map[string]any{"volumes": []any{
			map[string]any{"type": "bind", "source": data, "target": "/x", "bind": map[string]any{"propagation": "rshared"}},
		}}), "propagation is not allowed"},
		{"mount type", service(map[string]any{"volumes": []any{map[string]any{"type": "npipe", "source": "x", "target": "/x"}}}), "type npipe"},

		{"another app's volume", map[string]any{"volumes": map[string]any{"data": map[string]any{"name": "shop_data"}}}, "not the app's"},
		{"disk as a volume", map[string]any{"volumes": map[string]any{"cache": map[string]any{"name": "web_cache", "driver_opts": map[string]any{"device": "/dev/sda1"}}}}, "driver_opts is not allowed"},
		{"external volume", map[string]any{"volumes": map[string]any{"cache": map[string]any{"name": "web_cache", "external": true}}}, "external is not allowed"},
		{"another app's network", map[string]any{"networks": map[string]any{"db": map[string]any{"name": "shop_default", "external": true}}}, "joins shop_default"},
		{"network named like another", map[string]any{"networks": map[string]any{"default": map[string]any{"name": "shop_default"}}}, "not the app's"},
		{"own subnet", map[string]any{"networks": map[string]any{"default": map[string]any{"name": "web_default", "ipam": map[string]any{"config": []any{map[string]any{"subnet": "10.0.0.0/8"}}}}}}, "ipam is not allowed"},
		{"macvlan", map[string]any{"networks": map[string]any{"default": map[string]any{"name": "web_default", "driver": "macvlan"}}}, "driver macvlan"},
		{"moin's network label", map[string]any{"networks": map[string]any{"default": map[string]any{"name": "web_default", "labels": map[string]any{labelNetwork: "true"}}}}, "the label " + labelNetwork},
		{"the proxy's network", map[string]any{"networks": map[string]any{proxyNetwork: map[string]any{"name": proxyNetwork, "external": true}}}, "the proxy's network is the proxy's alone"},
		{"the proxy's network by another name", map[string]any{"networks": map[string]any{"web": map[string]any{"name": proxyNetwork, "external": true}}}, "the proxy's network is the proxy's alone"},
		{"the proxy's network as the app's own", map[string]any{"networks": map[string]any{proxyNetwork: map[string]any{"name": proxyNetwork}}}, "the proxy's network is the proxy's alone"},
		{"an alias where the proxy is", service(map[string]any{"image": "nginx", "networks": map[string]any{"default": map[string]any{"aliases": []any{"shop-web-1"}}}}), "aliases are not allowed"},
		{"a container's name where the proxy is", map[string]any{"services": map[string]any{"shop-web-1": map[string]any{"image": "nginx", "networks": map[string]any{"default": nil}}}}, "rename the service"},
		{"a container's name on default by itself", map[string]any{"services": map[string]any{"shop-web-1": map[string]any{"image": "nginx"}}}, "rename the service"},
		{"the proxy's name where the proxy is", map[string]any{"services": map[string]any{proxyName: map[string]any{"image": "nginx"}}}, "rename the service"},
		{"a container's hostname where the proxy is", service(map[string]any{"image": "nginx", "hostname": "shop-web-1"}), "its hostname shop-web-1"},
		{"another app container hostname where the proxy is", service(map[string]any{"image": "nginx", "hostname": "otherapp-web-1"}), "its hostname otherapp-web-1"},
		{"hostname with variable where the proxy is", service(map[string]any{"image": "nginx", "hostname": "${H}"}), "its hostname ${H}"},
		{"hostname with bare variable where the proxy is", service(map[string]any{"image": "nginx", "hostname": "$H"}), "its hostname $H"},
		{"the proxy's hostname where the proxy is", service(map[string]any{"image": "nginx", "hostname": proxyName}), "its hostname"},
		{"a hostname of its own", service(map[string]any{"image": "nginx", "hostname": "web"}), ""},
		{"such a hostname on a network the proxy does not join", service(map[string]any{"image": "nginx", "hostname": "shop-web-1", "networks": map[string]any{"back": nil}}), ""},
		{"an address where the proxy is", service(map[string]any{"image": "nginx", "networks": map[string]any{"default": map[string]any{"ipv4_address": "172.30.0.9"}}}), ""},
		{"such a name on a network the proxy does not join", map[string]any{"services": map[string]any{"web-1": map[string]any{"image": "nginx", "networks": map[string]any{"back": nil}}}}, ""},
		{"an alias on a network the proxy does not join", service(map[string]any{"image": "nginx", "networks": map[string]any{"back": map[string]any{"aliases": []any{"api"}}}}), ""},
		{"secret from a file", map[string]any{"secrets": map[string]any{"s": map[string]any{"file": "/var/run/docker.sock"}}}, "file is not allowed"},
		{"config from a file", map[string]any{"configs": map[string]any{"c": map[string]any{"file": "/etc/shadow"}}}, "file is not allowed"},
		{"build context of the server", service(map[string]any{"build": map[string]any{"context": "/root"}}), "context /root"},
		{"build contexts", service(map[string]any{"build": map[string]any{"context": src, "additional_contexts": map[string]any{"x": "/"}}}), "additional_contexts is not allowed"},
		{"build ssh", service(map[string]any{"build": map[string]any{"context": src, "ssh": []any{"default"}}}), "ssh is not allowed"},
		{"privileged build", service(map[string]any{"build": map[string]any{"context": src, "privileged": true}}), "privileged is not allowed"},
		{"Dockerfile of the server", service(map[string]any{"build": map[string]any{"context": src, "dockerfile": "/etc/shadow"}}), "Dockerfile /etc/shadow"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reason := box.check(test.config)
			if test.want == "" && reason != "" || test.want != "" && !strings.Contains(reason, test.want) {
				t.Fatalf("reason = %q, want %q", reason, test.want)
			}
		})
	}
}

func TestAppRoomMounts(t *testing.T) {
	media := t.TempDir()
	box := appRoom{dataDir: t.TempDir(), deploysDir: t.TempDir(), mounts: []string{media}}
	bind := func(source string) map[string]any {
		return map[string]any{"services": map[string]any{"web": map[string]any{"volumes": []any{
			map[string]any{"type": "bind", "source": source, "target": "/media", "read_only": true},
		}}}}
	}
	if reason := box.check(bind(media)); reason != "" {
		t.Fatalf("refused a folder of mounts: %s", reason)
	}
	reason := box.check(bind(filepath.Dir(media)))
	if !strings.Contains(reason, notAppFolder) {
		t.Fatalf("reason = %q", reason)
	}
	if err := refusedCompose(reason).Error(); !strings.Contains(err, "mounts: <folder>") || strings.Count(err, "Allow") != 1 {
		t.Errorf("refusedCompose = %q", err)
	}
	if err := refusedCompose("privileged: true").Error(); !strings.Contains(err, "server_access: true") || strings.Contains(err, "mounts:") {
		t.Errorf("refusedCompose = %q", err)
	}
}

func TestAppRoomNested(t *testing.T) {
	appDir := t.TempDir()
	data := filepath.Join(appDir, "volumes", "data")
	if err := os.MkdirAll(filepath.Join(data, "db"), 0o755); err != nil {
		t.Fatal(err)
	}
	box := appRoom{dataDir: filepath.Join(appDir, "volumes"), deploysDir: filepath.Join(appDir, "deploys")}
	inner := map[string]any{"services": map[string]any{"web": map[string]any{"volumes": []any{
		map[string]any{"type": "bind", "source": filepath.Join(data, "db"), "target": "/db"},
	}}}}
	if reason := box.check(inner); reason != "" {
		t.Fatalf("refused alone: %s", reason)
	}
	box.writable = []string{data}
	if reason := box.check(inner); !strings.Contains(reason, "which a container can write") {
		t.Fatalf("reason = %q", reason)
	}
	box.writable = []string{filepath.Join(data, "db")}
	if reason := box.check(inner); reason != "" {
		t.Fatalf("refused the same folder: %s", reason)
	}
}

func TestDataFolderThroughLink(t *testing.T) {
	appDir := t.TempDir()
	outside := t.TempDir()
	volumesDir := filepath.Join(appDir, "volumes")
	src := filepath.Join(appDir, "deploys", "2", "src")
	for _, dir := range []string{filepath.Join(volumesDir, "a"), src} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(volumesDir, "a", "l")); err != nil {
		t.Fatal(err)
	}
	mount := map[string]any{"type": "bind", "source": filepath.Join(src, "a", "l", "x")}
	if err := moveDataMount(mount, src, volumesDir); err == nil || !strings.Contains(err.Error(), "leads out of the app") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "x")); err == nil {
		t.Fatal("made a folder through the link")
	}
	fresh := map[string]any{"type": "bind", "source": filepath.Join(src, "data")}
	if err := moveDataMount(fresh, src, filepath.Join(t.TempDir(), "volumes")); err != nil {
		t.Fatalf("a first data folder: %v", err)
	}
}

func TestAppRoomEnvFile(t *testing.T) {
	room := appRoom{project: "web", envFile: "/var/lib/moin/apps/web/app.env", deploysDir: "/var/lib/moin/apps/web/deploys"}
	own := map[string]any{"services": map[string]any{"web": map[string]any{"image": "nginx", "env_file": []any{
		map[string]any{"path": "/var/lib/moin/apps/web/deploys/2/src/web.env", "required": true},
		"/var/lib/moin/apps/web/app.env",
	}}}}
	if reason := room.check(own); reason != "" {
		t.Fatalf("the app's own env files: %s", reason)
	}
	for _, file := range []any{"/var/lib/moin/apps/shop/app.env", map[string]any{"path": "/var/lib/moin/apps/web/deploys/2/compose.json"}} {
		other := map[string]any{"services": map[string]any{"web": map[string]any{"image": "nginx", "env_file": []any{file}}}}
		if reason := room.check(other); !strings.Contains(reason, "neither the app's env file nor in its source") {
			t.Fatalf("%v: %q", file, reason)
		}
	}
}

func TestAppRoomOddShapes(t *testing.T) {
	room := appRoom{project: "web", envFile: "/var/lib/moin/apps/web/app.env"}
	for _, service := range []map[string]any{
		{"image": "nginx", "build": "/"},
		{"image": "nginx", "env_file": "/etc/hostname"},
		{"image": "nginx", "env_file": []any{42}},
		{"image": "nginx", "env_file": []any{map[string]any{"required": false}}},
	} {
		config := map[string]any{"services": map[string]any{"web": service}}
		if reason := room.check(config); reason == "" {
			t.Errorf("%v passed", service)
		}
	}
}

func TestCopyServicePlacesHostname(t *testing.T) {
	service := map[string]any{"image": "nginx", "hostname": "${H}"}
	filled := map[string]any{"image": "nginx", "hostname": "otherapp-web-1"}
	copyServicePlaces(service, filled)
	if service["hostname"] != "otherapp-web-1" {
		t.Fatalf("hostname = %v, want otherapp-web-1", service["hostname"])
	}
	box := appRoom{project: "web", proxyNetworks: []string{"default"}}
	if reason := box.check(map[string]any{"services": map[string]any{"web": service}}); !strings.Contains(reason, "otherapp-web-1") {
		t.Fatalf("reason = %q, want rejection of interpolated hostname", reason)
	}

	scan := map[string]any{"services": map[string]any{"web": map[string]any{"image": "nginx", "hostname": "secret-value"}}}
	stripIgnoredSecretFields(scan)
	web := scan["services"].(map[string]any)["web"].(map[string]any)
	if web["hostname"] != "secret-value" {
		t.Fatalf("hostname was stripped from secret scan: %v", web)
	}
}

func TestAppRoomRefusesMountSymlinksInsideAppAndMounts(t *testing.T) {
	appDir := t.TempDir()
	volumesDir := filepath.Join(appDir, "volumes")
	data := filepath.Join(volumesDir, "data")
	otherSub := filepath.Join(volumesDir, "other", "sub")
	media := t.TempDir()
	mediaSub := filepath.Join(media, "sub")
	for _, dir := range []string{data, otherSub, mediaSub} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dataLink := filepath.Join(data, "link")
	if err := os.Symlink("../other", dataLink); err != nil {
		t.Fatal(err)
	}
	mediaLink := filepath.Join(media, "link")
	if err := os.Symlink("sub", mediaLink); err != nil {
		t.Fatal(err)
	}
	box := appRoom{
		dataDir:    volumesDir,
		deploysDir: filepath.Join(appDir, "deploys"),
		mounts:     []string{media},
	}
	bind := func(source string) map[string]any {
		return map[string]any{"services": map[string]any{"web": map[string]any{"volumes": []any{
			map[string]any{"type": "bind", "source": source, "target": "/x"},
		}}}}
	}
	for _, tc := range []struct {
		name   string
		source string
	}{
		{"symlink inside data pointing to sibling in volumes", dataLink},
		{"nested path through symlink inside data", filepath.Join(dataLink, "sub")},
		{"symlink inside allowed mount", mediaLink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if reason := box.check(bind(tc.source)); !strings.Contains(reason, "symlink") {
				t.Fatalf("check(%s) = %q, want symlink rejection", tc.source, reason)
			}
		})
	}
	if reason := box.check(bind(otherSub)); reason != "" {
		t.Fatalf("real directory inside volumes was rejected: %q", reason)
	}
	if reason := box.check(bind(mediaSub)); reason != "" {
		t.Fatalf("real directory inside allowed mount was rejected: %q", reason)
	}
}
