package protocol

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const MaxManifestBytes = 64 << 10

type Manifest struct {
	App            string              `yaml:"app" json:"app"`
	Server         string              `yaml:"server" json:"server"`
	Domains        []string            `yaml:"domains,omitempty" json:"domains,omitempty"`
	ServiceDomains map[string][]string `yaml:"service_domains,omitempty" json:"service_domains,omitempty"`
	Backups        string              `yaml:"backups,omitempty" json:"backups,omitempty"`
	Keep           string              `yaml:"keep,omitempty" json:"keep,omitempty"`
	Files          bool                `yaml:"files,omitempty" json:"files,omitempty"`
	Networks       []string            `yaml:"networks,omitempty" json:"networks,omitempty"`
	Follow         *ManifestFollow     `yaml:"follow,omitempty" json:"follow,omitempty"`
	Image          string              `yaml:"image,omitempty" json:"image,omitempty"`
}

type ManifestFollow struct {
	Repo   string `yaml:"repo,omitempty" json:"repo,omitempty"`
	Branch string `yaml:"branch,omitempty" json:"branch,omitempty"`
	Path   string `yaml:"path,omitempty" json:"path,omitempty"`
	Image  string `yaml:"image,omitempty" json:"image,omitempty"`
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
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(clean); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func normalizeAndValidateManifest(m Manifest) (Manifest, error) {
	m.App = strings.TrimSpace(m.App)
	m.Server = strings.TrimSpace(m.Server)
	m.Backups = strings.ToLower(strings.TrimSpace(m.Backups))
	m.Keep = strings.ToLower(strings.TrimSpace(m.Keep))
	m.Image = strings.TrimSpace(m.Image)
	if err := CheckName(m.App); err != nil {
		return Manifest{}, fmt.Errorf("app: %w", err)
	}
	if err := CheckName(m.Server); err != nil {
		return Manifest{}, fmt.Errorf("server: %w", err)
	}
	if err := cleanManifestDomains(&m); err != nil {
		return Manifest{}, err
	}
	if err := cleanManifestBackups(&m); err != nil {
		return Manifest{}, err
	}
	if err := cleanManifestNetworks(&m); err != nil {
		return Manifest{}, err
	}
	if err := cleanManifestFollow(&m); err != nil {
		return Manifest{}, err
	}
	if m.Image != "" && strings.ContainsAny(m.Image, " \t\r\n") {
		return Manifest{}, errors.New("image: must not contain whitespace")
	}
	return m, nil
}

func cleanManifestDomains(m *Manifest) error {
	seen := map[string]bool{}
	for i, raw := range m.Domains {
		d := strings.ToLower(strings.TrimSpace(raw))
		if !ValidDomain(d) {
			return fmt.Errorf("domains: %q is not a valid domain", raw)
		}
		if seen[d] {
			return fmt.Errorf("domains: %s is listed twice", d)
		}
		seen[d] = true
		m.Domains[i] = d
	}
	if len(m.ServiceDomains) == 0 {
		m.ServiceDomains = nil
		return nil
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
	switch m.Backups {
	case "", "off", "hourly", "daily":
	default:
		if err := validateManifestSpan(m.Backups, 5, 'm'); err != nil {
			return fmt.Errorf("backups: %w", err)
		}
	}
	if m.Keep != "" {
		if err := validateManifestSpan(m.Keep, 1, 'd'); err != nil {
			return fmt.Errorf("keep: %w", err)
		}
	}
	return nil
}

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
	if m.Follow == nil {
		return nil
	}
	f := m.Follow
	f.Repo = strings.TrimSpace(f.Repo)
	f.Branch = strings.TrimSpace(f.Branch)
	f.Path = strings.TrimSpace(f.Path)
	f.Image = strings.TrimSpace(f.Image)
	if f.Image == "" && f.Repo == "" && f.Branch == "" && f.Path == "" {
		m.Follow = nil
		return nil
	}
	if f.Image != "" {
		if f.Repo != "" || f.Branch != "" || f.Path != "" {
			return errors.New("follow: set either image or repo+branch, not both")
		}
		if strings.ContainsAny(f.Image, " \t\r\n") {
			return errors.New("follow.image: must not contain whitespace")
		}
		return nil
	}
	if m.Image != "" {
		return errors.New("image and follow.repo do not go together: follow.image deploys a new image, follow.repo builds the branch")
	}
	if f.Repo == "" || f.Branch == "" {
		return errors.New("follow: set both repo and branch, or set image")
	}
	if strings.ContainsAny(f.Repo, " \t\r\n") || strings.ContainsAny(f.Branch, " \t\r\n") {
		return errors.New("follow: repo and branch must not contain whitespace")
	}
	if f.Path != "" {
		cleaned, err := CleanSubpath(f.Path)
		if err != nil {
			return fmt.Errorf("follow.path: %w", err)
		}
		f.Path = cleaned
	}
	return nil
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
