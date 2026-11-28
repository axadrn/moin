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

// A server pulls images from a registry with Docker's own logins: `moin
// registry set` is `docker login` as root, `moin registry rm` is `docker
// logout`. They live where Docker keeps them, in root's config.json, and
// nowhere else. A deploy, a build and a follow all read them there.

// dockerHub is how moin names Docker Hub, which Docker keeps under hubKey.
const (
	dockerHub = "docker.io"
	hubKey    = "https://index.docker.io/v1/"
)

// dockerConfigDir is the folder of root's Docker config.
func dockerConfigDir() string {
	return cmp.Or(os.Getenv("DOCKER_CONFIG"), "/root/.docker")
}

// Registry is a login of this server at a registry. Token only comes in,
// with `moin registry set`; it is never answered.
type Registry struct {
	Registry string `json:"registry"`
	User     string `json:"user"`
	Token    string `json:"token,omitempty"`
}

// registryName is a registry's host, with a port when it has one.
var registryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]+)?$`)

// RegistriesHere lists the registries this server is logged in to.
func RegistriesHere() ([]Registry, error) {
	logins, err := dockerLogins()
	if err != nil {
		return nil, err
	}
	list := []Registry{}
	for _, login := range logins {
		list = append(list, Registry{Registry: login.Registry, User: login.User})
	}
	slices.SortFunc(list, func(a, b Registry) int { return cmp.Compare(a.Registry, b.Registry) })
	return list, nil
}

// dockerLogins are the logins in root's Docker config, with their
// tokens. A login a credential helper keeps has neither user nor token.
func dockerLogins() ([]Registry, error) {
	body, err := os.ReadFile(filepath.Join(dockerConfigDir(), "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var config struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, fmt.Errorf("read Docker's config.json: %w", err)
	}
	var logins []Registry
	for key, login := range config.Auths {
		// auth is user:token in base64. Docker leaves it empty when a
		// credential helper keeps the login.
		decoded, _ := base64.StdEncoding.DecodeString(login.Auth)
		user, token, _ := strings.Cut(string(decoded), ":")
		logins = append(logins, Registry{Registry: registryOf(key), User: user, Token: token})
	}
	return logins, nil
}

// registryOf is the registry of a key in Docker's config: the host, and
// docker.io for Docker Hub.
func registryOf(key string) string {
	if key == hubKey {
		return dockerHub
	}
	key = strings.TrimPrefix(strings.TrimPrefix(key, "https://"), "http://")
	host, _, _ := strings.Cut(key, "/")
	return host
}

// SetRegistryHere logs this server in to a registry. Docker asks the
// registry, so a wrong token fails here and nothing is kept.
func SetRegistryHere(ctx context.Context, login Registry) error {
	if !registryName.MatchString(login.Registry) {
		return fmt.Errorf("%q is not a registry: its host, like ghcr.io", login.Registry)
	}
	if login.User == "" || login.Token == "" {
		return errors.New("a login needs a user and a token")
	}
	args := []string{"login", "--username=" + login.User, "--password-stdin"}
	if login.Registry != dockerHub {
		args = append(args, login.Registry)
	}
	_, err := registryDocker(ctx, strings.NewReader(login.Token), args...)
	if err != nil {
		return fmt.Errorf("the login was refused by %s: %w", login.Registry, err)
	}
	return nil
}

// RemoveRegistryHere logs this server out of a registry.
func RemoveRegistryHere(ctx context.Context, registry string) error {
	list, err := RegistriesHere()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(each Registry) bool { return each.Registry == registry }) {
		return fmt.Errorf("this server has no login for %s: see them with `%s registry <server>`", registry, build.Name)
	}
	args := []string{"logout"}
	if registry != dockerHub {
		args = append(args, registry)
	}
	_, err = registryDocker(ctx, nil, args...)
	return err
}

// Pulled is an image the server pulled, with its ID.
type Pulled struct {
	Image string `json:"image"`
	ID    string `json:"id"`
}

// PullHere pulls image from its registry, with the server's login for it.
func PullHere(ctx context.Context, image string) (Pulled, error) {
	id, err := pullImage(ctx, image)
	return Pulled{Image: image, ID: id}, err
}

// pullImage pulls image and returns its ID, like sha256:3f2a…. An image
// the server has already costs one question to the registry.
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

// haveRemoteDigest reports whether the image on this server is the one the
// registry has under its tag. It asks for the digest only: Docker Hub counts
// every pull against a limit, and a pull every minute would reach it. Any
// doubt says no, and the image is pulled.
func haveRemoteDigest(ctx context.Context, image string) bool {
	have, err := registryDocker(ctx, nil, "image", "inspect", "--format", RepoDigests, "--", image)
	return err == nil && InDigests(have, remoteDigest(ctx, image))
}

// Digest is what the registry has under the tag of an image, like
// sha256:3f2a…, or "" when it has nothing there.
type Digest struct {
	Image  string `json:"image"`
	Digest string `json:"digest"`
}

// DigestHere asks the registry, with the server's login, for the digest
// under the tag of image. It pulls nothing.
func DigestHere(ctx context.Context, image string) (Digest, error) {
	if !validImage(image) {
		return Digest{}, fmt.Errorf("%q is not an image", image)
	}
	return Digest{Image: image, Digest: remoteDigest(ctx, image)}, nil
}

// remoteDigest is the digest the registry has under the tag of image, ""
// when it has none or can't say. It asks with HEAD, which Docker Hub
// does not count as a pull, with the server's login for the registry.
func remoteDigest(ctx context.Context, image string) string {
	registry, repository, tag := splitImage(image)
	if tag == "" {
		return ""
	}
	var login Registry
	logins, _ := dockerLogins()
	for _, each := range logins {
		if each.Registry == registry {
			login = each
		}
	}
	host := registry
	if registry == dockerHub {
		host = "registry-1.docker.io"
	}
	address := "https://" + host + "/v2/" + repository + "/manifests/" + tag
	response, err := headManifest(ctx, address, "")
	if err == nil && response.StatusCode == http.StatusUnauthorized {
		authorization := authorize(ctx, response.Header.Get("WWW-Authenticate"), login)
		response, err = headManifest(ctx, address, authorization)
	}
	if err != nil || response.StatusCode != http.StatusOK {
		return ""
	}
	return response.Header.Get("Docker-Content-Digest")
}

// manifestTypes are the kinds of manifest a tag may name: a list of
// platforms, or one image, in Docker's and in OCI's format.
var manifestTypes = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}

// registryClient asks registries for digests.
var registryClient = &http.Client{Timeout: 30 * time.Second}

// headManifest asks for the manifest at address with HEAD.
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

// authorize answers the challenge of a registry, in WWW-Authenticate:
// Basic with the login, or Bearer with a token from where it says, for
// the login or for anyone. "" when it can't.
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
	params := map[string]string{}
	for _, part := range strings.Split(rest, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		params[key] = strings.Trim(value, `"`)
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" && realm.Scheme != "http" {
		return ""
	}
	query := realm.Query()
	for _, key := range []string{"service", "scope"} {
		if params[key] != "" {
			query.Set(key, params[key])
		}
	}
	realm.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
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

// splitImage splits an image the way Docker reads it: the registry, the
// repository in it, and the tag, latest when it names none. The first
// part is a registry when it has a dot or a port, or is localhost; else
// it is Docker Hub, whose images of one part live under library/. An
// image pinned to a digest has no tag: "".
func splitImage(image string) (registry, repository, tag string) {
	if strings.Contains(image, "@") {
		return "", "", ""
	}
	registry, repository = dockerHub, image
	if first, rest, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		registry, repository = first, rest
	}
	tag = "latest"
	if i := strings.LastIndex(repository, ":"); i > strings.LastIndex(repository, "/") {
		repository, tag = repository[:i], repository[i+1:]
	}
	if registry == dockerHub && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}
	return registry, repository, tag
}

// RepoDigests is the format for docker image inspect that lists the
// digests an image has in registries, one per line, like
// ghcr.io/ada/my-app@sha256:3f2a….
const RepoDigests = "{{range .RepoDigests}}{{println .}}{{end}}"

// InDigests reports whether digest is one of the digests an image has, as
// RepoDigests lists them. So the image is the very one the registry has.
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

// imageID is Docker's ID of an image on this server.
func imageID(ctx context.Context, image string) (string, error) {
	id, err := registryDocker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", "--", image)
	return strings.TrimSpace(id), err
}

// validImage reports whether image can name an image, and is no option.
func validImage(image string) bool {
	return image != "" && !strings.HasPrefix(image, "-") && !strings.ContainsAny(image, " \t\n")
}

// registryDocker runs docker with root's Docker config and returns what it
// printed. A failure is what docker said, on one line.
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

// shortID is the first 12 characters of an image ID, as docker shows it.
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	return id[:min(len(id), 12)]
}
