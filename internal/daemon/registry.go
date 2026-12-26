package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const (
	dockerDefaultRegistry = "docker.io"
	dockerDefaultKey      = "https://index.docker.io/v1/"
)

func dockerConfigDir() string {
	return cmp.Or(os.Getenv("DOCKER_CONFIG"), "/root/.docker")
}

type Registry struct {
	Registry string `json:"registry"`
	User     string `json:"user"`
	Token    string `json:"token,omitempty"`
}

var registryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]+)?$`)

func RegistriesOnServer() ([]Registry, error) {
	config, err := readDockerConfig()
	if err != nil {
		return nil, err
	}
	list := []Registry{}
	for key, login := range config.Auths {
		user, _ := login.decode()
		list = append(list, Registry{Registry: registryOf(key), User: user})
	}
	slices.SortFunc(list, func(a, b Registry) int { return cmp.Compare(a.Registry, b.Registry) })
	return list, nil
}

type dockerConfig struct {
	Auths       map[string]dockerAuth `json:"auths"`
	CredsStore  string                `json:"credsStore"`
	CredHelpers map[string]string     `json:"credHelpers"`
}

type dockerAuth struct {
	Auth string `json:"auth"`
}

func (a dockerAuth) decode() (user, token string) {
	decoded, _ := base64.StdEncoding.DecodeString(a.Auth)
	user, token, _ = strings.Cut(string(decoded), ":")
	return user, token
}

func readDockerConfig() (dockerConfig, error) {
	var config dockerConfig
	body, err := os.ReadFile(filepath.Join(dockerConfigDir(), "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(body, &config); err != nil {
		return config, fmt.Errorf("read Docker's config.json: %w", err)
	}
	return config, nil
}

func loginFor(ctx context.Context, registry string) (Registry, error) {
	config, err := readDockerConfig()
	if err != nil {
		return Registry{}, err
	}
	key := registry
	if registry == dockerDefaultRegistry {
		key = dockerDefaultKey
	}
	if helper := cmp.Or(config.CredHelpers[key], config.CredsStore); helper != "" {
		command := exec.CommandContext(ctx, "docker-credential-"+helper, "get")
		command.Stdin = strings.NewReader(key)
		out, err := command.Output()
		var answer struct{ Username, Secret string }
		if err == nil && json.Unmarshal(out, &answer) == nil {
			return Registry{Registry: registry, User: answer.Username, Token: answer.Secret}, nil
		}
	}
	for each, auth := range config.Auths {
		if registryOf(each) == registry {
			user, token := auth.decode()
			return Registry{Registry: registry, User: user, Token: token}, nil
		}
	}
	return Registry{Registry: registry}, nil
}

func registryOf(key string) string {
	if key == dockerDefaultKey {
		return dockerDefaultRegistry
	}
	key = strings.TrimPrefix(strings.TrimPrefix(key, "https://"), "http://")
	host, _, _ := strings.Cut(key, "/")
	return host
}

func SetRegistryOnServer(ctx context.Context, login Registry) error {
	if !registryName.MatchString(login.Registry) {
		return fmt.Errorf("%q is not a registry: its host, like ghcr.io", login.Registry)
	}
	if login.User == "" || login.Token == "" {
		return errors.New("a login needs a user and a token")
	}
	args := []string{"login", "--username=" + login.User, "--password-stdin"}
	if login.Registry != dockerDefaultRegistry {
		args = append(args, login.Registry)
	}
	_, err := registryDocker(ctx, strings.NewReader(login.Token), args...)
	if err != nil {
		return fmt.Errorf("the login was refused by %s: %w", login.Registry, err)
	}
	return nil
}

func RemoveRegistryOnServer(ctx context.Context, registry string) error {
	list, err := RegistriesOnServer()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(each Registry) bool { return each.Registry == registry }) {
		return fmt.Errorf("this server has no login for %s: see them with `%s registry --server <server>`", registry, build.Name)
	}
	args := []string{"logout"}
	if registry != dockerDefaultRegistry {
		args = append(args, registry)
	}
	_, err = registryDocker(ctx, nil, args...)
	return err
}

type Pulled struct {
	Image string `json:"image"`
	ID    string `json:"id"`
}

func PullOnServer(ctx context.Context, image string) (Pulled, error) {
	id, err := pullImage(ctx, image)
	return Pulled{Image: image, ID: id}, err
}

func pullImage(ctx context.Context, image string) (string, error) {
	if !validImage(image) {
		return "", fmt.Errorf("%q is not an image", image)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if id, err := imageID(ctx, image); err == nil && haveRemoteDigest(ctx, image) {
		return id, nil
	}
	if _, err := registryDocker(ctx, nil, "pull", "--quiet", "--", image); err != nil {
		return "", err
	}
	return imageID(ctx, image)
}

func haveRemoteDigest(ctx context.Context, image string) bool {
	have, err := registryDocker(ctx, nil, "image", "inspect", "--format", RepoDigests, "--", image)
	if err != nil {
		return false
	}
	digest, err := remoteDigest(ctx, image)
	if err != nil {
		slog.Warn("the registry did not say the digest, so the image is pulled", "image", image, "error", err)
	}
	return InDigests(have, digest)
}

type Digest struct {
	Image  string `json:"image"`
	Digest string `json:"digest"`
	Error  string `json:"error,omitempty"`
}

func DigestOnServer(ctx context.Context, image string) (Digest, error) {
	if !validImage(image) {
		return Digest{}, fmt.Errorf("%q is not an image", image)
	}
	digest, err := remoteDigest(ctx, image)
	if err != nil {
		return Digest{Image: image, Error: err.Error()}, nil
	}
	return Digest{Image: image, Digest: digest}, nil
}

func remoteDigest(ctx context.Context, image string) (string, error) {
	registry, repository, tag := splitImage(image)
	if tag == "" {
		return "", fmt.Errorf("%s names no tag to follow", image)
	}
	login, err := loginFor(ctx, registry)
	if err != nil {
		return "", err
	}
	host := registry
	if registry == dockerDefaultRegistry {
		host = "registry-1.docker.io"
	}
	address := "https://" + host + "/v2/" + repository + "/manifests/" + tag
	response, err := headManifest(ctx, address, "")
	if err == nil && response.StatusCode == http.StatusUnauthorized {
		authorization := authorize(ctx, response.Header.Get("WWW-Authenticate"), login)
		response, err = headManifest(ctx, address, authorization)
	}
	if err != nil {
		return "", fmt.Errorf("ask %s for %s: %w", registry, image, err)
	}
	digest := response.Header.Get("Docker-Content-Digest")
	if response.StatusCode != http.StatusOK || digest == "" {
		return "", fmt.Errorf("%s did not name the digest of %s: HTTP %d", registry, image, response.StatusCode)
	}
	return digest, nil
}

var manifestTypes = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}

var registryClient = &http.Client{Timeout: 30 * time.Second}

func headManifest(ctx context.Context, address, authorization string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", strings.Join(manifestTypes, ", "))
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	response, err := registryClient.Do(request)
	if err != nil {
		return nil, err
	}
	response.Body.Close()
	return response, nil
}

func authorize(ctx context.Context, challenge string, login Registry) string {
	scheme, rest, _ := strings.Cut(challenge, " ")
	if strings.EqualFold(scheme, "basic") {
		if login.User == "" {
			return ""
		}
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(login.User+":"+login.Token))
	}
	if !strings.EqualFold(scheme, "bearer") {
		return ""
	}
	tokenURL := bearerTokenURL(rest)
	if tokenURL == "" {
		return ""
	}
	return fetchBearerToken(ctx, tokenURL, login)
}

func bearerTokenURL(rest string) string {
	params := map[string]string{}
	for _, part := range strings.Split(rest, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		params[key] = strings.Trim(value, `"`)
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" {
		return ""
	}
	query := realm.Query()
	for _, key := range []string{"service", "scope"} {
		if params[key] != "" {
			query.Set(key, params[key])
		}
	}
	realm.RawQuery = query.Encode()
	return realm.String()
}

func fetchBearerToken(ctx context.Context, tokenURL string, login Registry) string {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return ""
	}
	if login.User != "" {
		request.SetBasicAuth(login.User, login.Token)
	}
	response, err := registryClient.Do(request)
	if err != nil {
		return ""
	}
	defer response.Body.Close()
	var answer struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&answer) != nil {
		return ""
	}
	return "Bearer " + cmp.Or(answer.Token, answer.AccessToken)
}

func splitImage(image string) (registry, repository, tag string) {
	if strings.Contains(image, "@") {
		return "", "", ""
	}
	registry, repository = dockerDefaultRegistry, image
	if first, rest, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		registry, repository = first, rest
	}
	tag = "latest"
	if i := strings.LastIndex(repository, ":"); i > strings.LastIndex(repository, "/") {
		repository, tag = repository[:i], repository[i+1:]
	}
	if registry == dockerDefaultRegistry && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}
	return registry, repository, tag
}

const RepoDigests = "{{range .RepoDigests}}{{println .}}{{end}}"

func InDigests(list, digest string) bool {
	if digest == "" {
		return false
	}
	for _, line := range strings.Fields(list) {
		if strings.HasSuffix(line, "@"+digest) {
			return true
		}
	}
	return false
}

func imageID(ctx context.Context, image string) (string, error) {
	id, err := registryDocker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", "--", image)
	return strings.TrimSpace(id), err
}

func validImage(image string) bool {
	return image != "" && !strings.HasPrefix(image, "-") && !strings.ContainsAny(image, " \t\n")
}

func registryDocker(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "docker", args...)
	command.Env = append(os.Environ(), "DOCKER_CONFIG="+dockerConfigDir())
	command.Stdin = stdin
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		return "", errors.New(strings.Join(strings.Fields(cmp.Or(stderr.String(), err.Error())), " "))
	}
	return string(out), nil
}
