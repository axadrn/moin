package protocol

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const MaxManifestBytes = 64 << 10

const (
	BuildRailpack   = "railpack"
	BuildDockerfile = "dockerfile"
	BuildCompose    = "compose"
	BuildImage      = "image"
)

var Builds = []string{BuildRailpack, BuildDockerfile, BuildCompose, BuildImage}

const CommitVar = "MOIN_COMMIT"
const TagVar = "MOIN_TAG"

const commitPlace = "${" + CommitVar + "}"
const tagPlace = "${" + TagVar + "}"

type Manifest struct {
	App            string              `yaml:"app" json:"app"`
	Server         string              `yaml:"server" json:"server"`
	From           Source              `yaml:"from" json:"from"`
	Volumes        Volumes             `yaml:"volumes,omitempty" json:"volumes,omitzero"`
	Domains        []string            `yaml:"domains" json:"domains"`
	ServiceDomains map[string][]string `yaml:"service_domains,omitempty" json:"service_domains,omitempty"`
	Networks       []string            `yaml:"networks,omitempty" json:"networks,omitempty"`
	Backups        string              `yaml:"backups" json:"backups"`
	Keep           string              `yaml:"keep,omitempty" json:"keep,omitempty"`
	Files          *bool               `yaml:"files,omitempty" json:"files,omitempty"`
	Follow         *ManifestFollow     `yaml:"follow" json:"follow"`
}

type Source struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

func (s Source) MarshalYAML() (any, error) {
	if s.Kind == BuildRailpack {
		return s.Kind, nil
	}
	return map[string]string{s.Kind: s.Value}, nil
}

func (s *Source) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Value != BuildRailpack {
			return fmt.Errorf("from: %q is not one of railpack, dockerfile, image, compose: write from: railpack, or a block", node.Value)
		}
		*s = Source{Kind: BuildRailpack}
		return nil
	}
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 {
		return errors.New("from: write railpack, or one of dockerfile, image or compose")
	}
	kind := node.Content[0].Value
	value := node.Content[1]
	if !slices.Contains([]string{BuildDockerfile, BuildImage, BuildCompose}, kind) {
		return fmt.Errorf("from: %s is not one of railpack, dockerfile, image or compose", kind)
	}
	if value.Kind != yaml.ScalarNode || strings.TrimSpace(value.Value) == "" {
		return fmt.Errorf("from: %s needs a value, like %s: %s", kind, kind, map[string]string{BuildDockerfile: "Dockerfile", BuildImage: "ghcr.io/you/shop:${" + CommitVar + "}", BuildCompose: "compose.yml"}[kind])
	}
	*s = Source{Kind: kind, Value: value.Value}
	return nil
}

func (m Manifest) Kind() string { return m.From.Kind }

func (m Manifest) SourceFile() string {
	if m.From.Kind == BuildDockerfile || m.From.Kind == BuildCompose {
		return m.From.Value
	}
	return ""
}

func (m Manifest) ImageRef() string {
	if m.From.Kind == BuildImage {
		return m.From.Value
	}
	return ""
}

func (m Manifest) ImageUsesTag() bool { return strings.Contains(m.ImageRef(), tagPlace) }

type Volumes []string

func (v Volumes) IsZero() bool { return v == nil }

type ManifestFollow struct {
	Repo   string `yaml:"repo" json:"repo,omitempty"`
	Branch string `yaml:"branch,omitempty" json:"branch,omitempty"`
	Tag    string `yaml:"tag,omitempty" json:"tag,omitempty"`
}

const off = "off"

func (f ManifestFollow) Off() bool { return f == ManifestFollow{} }

func (f ManifestFollow) MarshalYAML() (any, error) {
	if f.Off() {
		return off, nil
	}
	type fields ManifestFollow
	return fields(f), nil
}

func (f *ManifestFollow) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && node.Value == off {
		*f = ManifestFollow{}
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return errors.New("follow: write off, or repo with branch or tag")
	}
	for i := 0; i < len(node.Content); i += 2 {
		if name := node.Content[i].Value; name != "repo" && name != "branch" && name != "tag" {
			return fmt.Errorf("follow: %s is not a field: it takes repo with branch or tag", name)
		}
	}
	type fields ManifestFollow
	if err := node.Decode((*fields)(f)); err != nil {
		return err
	}
	if f.Off() {
		return errors.New("follow: write off, or repo with branch or tag")
	}
	return nil
}

func ParseManifest(data []byte) (Manifest, error) {
	if len(data) > MaxManifestBytes {
		return Manifest{}, fmt.Errorf("manifest is larger than %d KB", MaxManifestBytes>>10)
	}
	if bytes.ContainsRune(data, 0) {
		return Manifest{}, errors.New("manifest contains a null byte")
	}
	var m Manifest
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&m); err != nil && !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("invalid manifest YAML: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Manifest{}, errors.New("manifest must contain a single YAML document")
	}
	return normalizeAndValidateManifest(m)
}

func FormatManifest(m Manifest) ([]byte, error) {
	clean, err := normalizeAndValidateManifest(m)
	if err != nil {
		return nil, err
	}
	var node yaml.Node
	if err := node.Encode(clean); err != nil {
		return nil, err
	}
	unquoteOff(&node)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&node); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func unquoteOff(mapping *yaml.Node) {
	for _, node := range mapping.Content {
		if node.Kind == yaml.ScalarNode && node.Value == off {
			node.Style = 0
		}
	}
}

func normalizeAndValidateManifest(m Manifest) (Manifest, error) {
	m.App = strings.TrimSpace(m.App)
	m.Server = strings.TrimSpace(m.Server)
	m.From.Kind = strings.ToLower(strings.TrimSpace(m.From.Kind))
	m.From.Value = strings.TrimSpace(m.From.Value)
	m.Backups = strings.ToLower(strings.TrimSpace(m.Backups))
	m.Keep = strings.ToLower(strings.TrimSpace(m.Keep))
	if err := checkManifestComplete(m); err != nil {
		return Manifest{}, err
	}
	if err := CheckName(m.App); err != nil {
		return Manifest{}, fmt.Errorf("app: %w", err)
	}
	if err := CheckName(m.Server); err != nil {
		return Manifest{}, fmt.Errorf("server: %w", err)
	}
	for _, clean := range []func(*Manifest) error{
		cleanManifestBuild, cleanManifestVolumes, cleanManifestDomains, cleanManifestBackups, cleanManifestNetworks, cleanManifestFollow,
	} {
		if err := clean(&m); err != nil {
			return Manifest{}, err
		}
	}
	return m, nil
}

func checkManifestComplete(m Manifest) error {
	backedUp := m.Backups != "" && m.Backups != off
	for _, field := range []struct {
		missing bool
		name    string
		example string
	}{
		{m.App == "", "app", "app: shop"},
		{m.Server == "", "server", "server: prod-1"},
		{m.Kind() == "", "from", "from: railpack, or from: with dockerfile: Dockerfile, image: ghcr.io/you/shop:${" + CommitVar + "}, or compose: compose.yml"},
		{m.Kind() != BuildCompose && m.Volumes == nil, "volumes", "volumes: [./data:/app/data], or volumes: [] to keep nothing"},
		{m.Domains == nil, "domains", "domains: [shop.example.com], or domains: [] for a link without a domain"},
		{m.Backups == "", "backups", "backups: hourly, daily, 15m or off"},
		{backedUp && m.Keep == "", "keep", "keep: 7d"},
		{backedUp && m.Files == nil, "files", "files: true to back up files too, or files: false"},
		{m.Follow == nil, "follow", "follow: off, or follow: with repo and branch or tag"},
	} {
		if field.missing {
			return fmt.Errorf("%s: is missing. Write `%s`", field.name, field.example)
		}
	}
	return nil
}

func cleanManifestBuild(m *Manifest) error {
	if !slices.Contains(Builds, m.From.Kind) {
		return fmt.Errorf("from: %q is not one of railpack, dockerfile, image, compose", m.From.Kind)
	}
	switch m.From.Kind {
	case BuildRailpack:
		if m.From.Value != "" {
			return errors.New("from: railpack takes no value")
		}
	case BuildDockerfile:
		cleaned, err := CleanSubpath(m.From.Value)
		if err != nil {
			return fmt.Errorf("from: dockerfile: %w", err)
		}
		m.From.Value = cleaned
	case BuildCompose:
		cleaned, err := CleanSubpath(m.From.Value)
		if err != nil {
			return fmt.Errorf("from: compose: %w", err)
		}
		m.From.Value = cleaned
	case BuildImage:
		if err := CheckImage(m.From.Value); err != nil {
			return fmt.Errorf("from: image: %w", err)
		}
	}
	return nil
}

func CheckImage(image string) error {
	if image == "" || strings.HasPrefix(image, "-") || strings.ContainsAny(image, " \t\r\n") {
		return fmt.Errorf("%q is not an image, like ghcr.io/you/shop:%s", image, commitPlace)
	}
	rest := strings.ReplaceAll(strings.ReplaceAll(image, commitPlace, ""), tagPlace, "")
	if strings.Contains(rest, "$") {
		return fmt.Errorf("%q takes only %s and %s as variables", image, commitPlace, tagPlace)
	}
	return nil
}

func cleanManifestVolumes(m *Manifest) error {
	if m.Kind() == BuildCompose {
		if m.Volumes != nil {
			return errors.New("volumes: does not go with compose:. Write them in the compose file")
		}
		return nil
	}
	cleaned, err := CleanVolumes(m.Volumes)
	if err != nil {
		return fmt.Errorf("volumes: %w", err)
	}
	m.Volumes = cleaned
	return nil
}

func CleanVolumes(raw []string) (Volumes, error) {
	targets, cleaned := map[string]bool{}, Volumes{}
	for _, each := range raw {
		volume, target, err := cleanVolume(each)
		if err != nil {
			return nil, err
		}
		if targets[target] {
			return nil, fmt.Errorf("%s is listed twice", target)
		}
		targets[target] = true
		cleaned = append(cleaned, volume)
	}
	return cleaned, nil
}

func cleanVolume(raw string) (volume, target string, err error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	wrong := fmt.Errorf("%q is not a volume: write a folder on the server and one in the container, like ./data:/app/data", raw)
	if len(parts) < 2 || len(parts) > 3 || strings.ContainsAny(raw, "$\\ \t\r\n") {
		return "", "", wrong
	}
	if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
		return "", "", wrong
	}
	source, target := parts[0], path.Clean(parts[1])
	if !path.IsAbs(target) || target == "/" || slices.Contains(strings.Split(parts[1], "/"), "..") {
		return "", "", wrong
	}
	switch {
	case strings.HasPrefix(source, "./"):
		cleaned, err := CleanSubpath(source)
		if err != nil {
			return "", "", wrong
		}
		source = "./" + cleaned
	case path.IsAbs(source) && !slices.Contains(strings.Split(source, "/"), ".."):
		source = path.Clean(source)
	case !ValidService(source):
		return "", "", wrong
	}
	parts[0], parts[1] = source, target
	return strings.Join(parts, ":"), target, nil
}

func (m Manifest) ImageOf(commit, tag string) string {
	image := strings.ReplaceAll(m.ImageRef(), commitPlace, commit)
	return strings.ReplaceAll(image, tagPlace, tag)
}

func VolumeName(volume string) string {
	source, _, _ := strings.Cut(volume, ":")
	if ValidService(source) {
		return source
	}
	return ""
}

func CheckDomains(domains []string) error {
	for i, domain := range domains {
		if !ValidDomain(domain) {
			return fmt.Errorf("%q is not a valid domain", domain)
		}
		if slices.Contains(domains[:i], domain) {
			return fmt.Errorf("%s is listed twice", domain)
		}
	}
	return nil
}

func cleanManifestDomains(m *Manifest) error {
	for i, raw := range m.Domains {
		m.Domains[i] = strings.ToLower(strings.TrimSpace(raw))
	}
	if err := CheckDomains(m.Domains); err != nil {
		return fmt.Errorf("domains: %w", err)
	}
	seen := map[string]bool{}
	for _, domain := range m.Domains {
		seen[domain] = true
	}
	if len(m.ServiceDomains) == 0 {
		m.ServiceDomains = nil
		return nil
	}
	if m.Kind() != BuildCompose {
		return fmt.Errorf("service_domains: does not go with %s, which has one service. Use domains", m.Kind())
	}
	cleaned := make(map[string][]string, len(m.ServiceDomains))
	for _, svc := range slices.Sorted(maps.Keys(m.ServiceDomains)) {
		if !ValidService(svc) {
			return fmt.Errorf("service_domains: %q is not a service name", svc)
		}
		list := m.ServiceDomains[svc]
		if len(list) == 0 {
			continue
		}
		cleanList, err := cleanServiceDomainList(svc, list, seen)
		if err != nil {
			return err
		}
		cleaned[svc] = cleanList
	}
	if len(cleaned) == 0 {
		m.ServiceDomains = nil
		return nil
	}
	m.ServiceDomains = cleaned
	return nil
}

func cleanServiceDomainList(svc string, list []string, seen map[string]bool) ([]string, error) {
	out := make([]string, len(list))
	for i, raw := range list {
		d := strings.ToLower(strings.TrimSpace(raw))
		if !ValidDomain(d) {
			return nil, fmt.Errorf("service_domains.%s: %q is not a valid domain", svc, raw)
		}
		if seen[d] {
			return nil, fmt.Errorf("service_domains.%s: %s is listed twice", svc, d)
		}
		seen[d] = true
		out[i] = d
	}
	return out, nil
}

func cleanManifestBackups(m *Manifest) error {
	if err := CheckBackups(m.Backups); err != nil {
		return fmt.Errorf("backups: %w", err)
	}
	if m.Keep == "" {
		return nil
	}
	if err := CheckKeep(m.Keep); err != nil {
		return fmt.Errorf("keep: %w", err)
	}
	return nil
}

func CheckBackups(every string) error {
	if slices.Contains([]string{off, "hourly", "daily"}, every) {
		return nil
	}
	return validateManifestSpan(every, 5, 'm')
}

func CheckKeep(span string) error { return validateManifestSpan(span, 1, 'd') }

func ManifestBackupEvery(raw string) (every string, off bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", false
	case "off":
		return "", true
	case "hourly":
		return "1h", false
	case "daily":
		return "1d", false
	default:
		return strings.ToLower(strings.TrimSpace(raw)), false
	}
}

func validateManifestSpan(word string, minVal int, minUnit byte) error {
	if len(word) < 2 {
		return fmt.Errorf("%q must be 15m, hourly, daily, off, or a span like 1h or 7d", word)
	}
	unit := word[len(word)-1]
	mult, ok := map[byte]int{'m': 1, 'h': 60, 'd': 60 * 24}[unit]
	n, err := strconv.Atoi(word[:len(word)-1])
	if !ok || err != nil || n < 1 || n > 10000 {
		return fmt.Errorf("%q is not a valid time span like 15m, 1h, or 7d", word)
	}
	minMult := map[byte]int{'m': 1, 'h': 60, 'd': 60 * 24}[minUnit]
	if n*mult < minVal*minMult {
		return fmt.Errorf("%s is too short (minimum %d%c)", word, minVal, minUnit)
	}
	return nil
}

func cleanManifestNetworks(m *Manifest) error {
	seen := map[string]bool{}
	for i, raw := range m.Networks {
		n := strings.TrimSpace(raw)
		if err := CheckName(n); err != nil {
			return fmt.Errorf("networks: %w", err)
		}
		if seen[n] {
			return fmt.Errorf("networks: %s is listed twice", n)
		}
		seen[n] = true
		m.Networks[i] = n
	}
	return nil
}

func cleanManifestFollow(m *Manifest) error {
	if m.Follow.Off() {
		if m.ImageUsesTag() {
			return errors.New("image: ${" + TagVar + "} needs follow: with a tag, like tag: v*")
		}
		return nil
	}
	f := *m.Follow
	f.Repo, f.Branch, f.Tag = strings.TrimSpace(f.Repo), strings.TrimSpace(f.Branch), strings.TrimSpace(f.Tag)
	m.Follow = &f
	if f.Repo == "" {
		return errors.New("follow: repo is missing, like repo: git@github.com:you/shop.git")
	}
	if (f.Branch == "") == (f.Tag == "") {
		return errors.New("follow: write branch or tag, one of them, like branch: main or tag: v*")
	}
	if strings.ContainsAny(f.Repo+f.Branch, " \t\r\n") {
		return errors.New("follow: repo and branch must not contain whitespace")
	}
	if f.Tag == "" {
		if m.ImageUsesTag() {
			return errors.New("image: ${" + TagVar + "} needs follow: with a tag, like tag: v*")
		}
		return nil
	}
	if err := CheckTag(f.Tag); err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	return nil
}

func CheckTag(pattern string) error {
	if !tagPattern.MatchString(pattern) {
		return fmt.Errorf("tag %q needs one * for the version number, like v*", pattern)
	}
	return nil
}

var tagPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]*\*[A-Za-z0-9._/-]*$`)

var versionPattern = regexp.MustCompile(`^[0-9]{1,18}(\.[0-9]{1,18})*$`)

func tagVersion(pattern, tag string) (string, bool) {
	before, after, _ := strings.Cut(pattern, "*")
	if len(tag) < len(before)+len(after) || !strings.HasPrefix(tag, before) || !strings.HasSuffix(tag, after) {
		return "", false
	}
	version := tag[len(before) : len(tag)-len(after)]
	return version, versionPattern.MatchString(version)
}

func NewestTag(pattern string, tags []string) string {
	newest := ""
	for _, tag := range tags {
		if _, ok := tagVersion(pattern, tag); ok && (newest == "" || TagIsNewer(pattern, tag, newest)) {
			newest = tag
		}
	}
	return newest
}

func NewestRemoteTag(pattern, lsRemote string) (tag, commit string) {
	commits := map[string]string{}
	for line := range strings.Lines(lsRemote) {
		id, name, _ := strings.Cut(strings.TrimSpace(line), "\trefs/tags/")
		name, peeled := strings.CutSuffix(name, "^{}")
		if _, seen := commits[name]; peeled || !seen {
			commits[name] = id
		}
	}
	tag = NewestTag(pattern, slices.Collect(maps.Keys(commits)))
	return tag, commits[tag]
}

func TagIsNewer(pattern, tag, than string) bool {
	version, ok := tagVersion(pattern, tag)
	old, oldOK := tagVersion(pattern, than)
	return ok && (!oldOK || compareVersions(version, old) > 0)
}

func compareVersions(a, b string) int {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(left), len(right)) {
		if order := cmp.Compare(versionPart(left, i), versionPart(right, i)); order != 0 {
			return order
		}
	}
	return 0
}

func versionPart(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	number, _ := strconv.Atoi(parts[i])
	return number
}

func IsManifestFile(name, base string) bool {
	stem := strings.TrimSuffix(base, ".yml")
	middle, ok := strings.CutPrefix(name, stem+".")
	if !ok {
		return false
	}
	if middle == "yml" {
		return true
	}
	environment, ok := strings.CutSuffix(middle, ".yml")
	return ok && ValidName(environment)
}

func CleanSubpath(raw string) (string, error) {
	odd := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }
	if strings.ContainsAny(raw, "\\:") || strings.ContainsFunc(raw, odd) {
		return "", fmt.Errorf("%q must be a relative path without spaces, colons or backslashes", raw)
	}
	cleaned := path.Clean(raw)
	outside := path.IsAbs(raw) || strings.Contains(raw, "..") || strings.HasPrefix(raw, "-") || strings.HasPrefix(cleaned, "-")
	if cleaned == "." || outside {
		return "", fmt.Errorf("%q must be a relative path inside the repository", raw)
	}
	return cleaned, nil
}
