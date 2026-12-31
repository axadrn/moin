package daemon

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var gitHostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?$`)

func CheckGitHost(host string) error {
	if host == "" || len(host) > 260 || strings.Contains(host, "..") || !gitHostPattern.MatchString(host) {
		return fmt.Errorf("%q is not a git host without https://, like github.com", host)
	}
	return nil
}

type GitHost struct {
	Host string `json:"host"`
}

type GitCredential struct {
	Host  string `json:"host"`
	Token string `json:"token"`
}

func GitHostsOnServer() ([]GitHost, error) {
	config, err := readConfig()
	if err != nil {
		return nil, err
	}
	hosts := make([]GitHost, 0, len(config.Git))
	for _, host := range slices.Sorted(maps.Keys(config.Git)) {
		hosts = append(hosts, GitHost{Host: host})
	}
	return hosts, nil
}

func SetGitHostOnServer(host, token string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if err := CheckGitHost(host); err != nil {
		return err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("the token is empty, nothing changed")
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return errors.New("the token must not contain spaces or newlines")
	}
	return changeConfig(func(config *Config) error {
		if config.Git == nil {
			config.Git = map[string]string{}
		}
		config.Git[host] = token
		return nil
	})
}

func RemoveGitHostOnServer(host string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if err := CheckGitHost(host); err != nil {
		return err
	}
	return changeConfig(func(config *Config) error {
		if _, ok := config.Git[host]; !ok {
			return fmt.Errorf("there is no token for %s", host)
		}
		delete(config.Git, host)
		return nil
	})
}

func (a *apps) gitToken(host string) (string, error) {
	config, err := readConfig()
	if err != nil {
		return "", err
	}
	return config.Git[strings.ToLower(host)], nil
}

func HTTPSRepo(repo string) string {
	trimmed := strings.TrimSpace(repo)
	clean := func(base, rest string) string {
		return base + "/" + strings.TrimRight(rest, "/")
	}
	if rest, ok := strings.CutPrefix(trimmed, "https://"); ok {
		return clean("https://"+hostPart(rest), pathPart(rest))
	}
	if rest, ok := strings.CutPrefix(trimmed, "http://"); ok {
		return clean("http://"+hostPart(rest), pathPart(rest))
	}
	if rest, ok := strings.CutPrefix(trimmed, "ssh://"); ok {
		authority, path, ok := strings.Cut(rest, "/")
		if !ok {
			return trimmed
		}
		_, host, found := strings.Cut(authority, "@")
		if !found {
			host = authority
		}
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		return clean("https://"+host, path)
	}
	if rest, ok := strings.CutPrefix(trimmed, "git@"); ok && strings.HasPrefix(rest, "[") {
		host, path, found := strings.Cut(rest, "]:")
		if found {
			return clean("https://"+host+"]", path)
		}
	} else if before, after, ok := strings.Cut(trimmed, ":"); ok && strings.Contains(before, "@") && !strings.Contains(before, "[") {
		_, host, _ := strings.Cut(before, "@")
		return clean("https://"+host, after)
	}
	return trimmed
}

func hostPart(rest string) string {
	host, _, _ := strings.Cut(rest, "/")
	return host
}

func pathPart(rest string) string {
	_, path, _ := strings.Cut(rest, "/")
	return path
}

func repoKey(repo string) string {
	parsed, err := url.Parse(HTTPSRepo(repo))
	if err != nil {
		return HTTPSRepo(repo)
	}
	path := strings.TrimSuffix(strings.TrimRight(parsed.Path, "/"), ".git")
	return strings.ToLower(parsed.Scheme + "://" + parsed.Host + path)
}

func SameRepo(a, b string) bool { return repoKey(a) == repoKey(b) }

func RepoHost(repo string) string {
	parsed, err := url.Parse(HTTPSRepo(repo))
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Host)
}

func gitAuthEnv(repo, token string) []string {
	parsed, err := url.Parse(HTTPSRepo(repo))
	if err != nil || token == "" || parsed.Scheme != "https" {
		return nil
	}
	origin := parsed.Scheme + "://" + parsed.Host + "/"
	user, secret := "x-access-token", token
	if name, value, ok := strings.Cut(token, ":"); ok && name != "" && value != "" {
		user, secret = name, value
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+secret))
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http." + origin + ".extraheader",
		"GIT_CONFIG_VALUE_0=Authorization: " + auth,
	}
}
