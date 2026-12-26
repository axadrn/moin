package provider

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

type Place struct {
	ID   string
	Name string
}

type Size struct {
	ID    string
	Label string
	Price string
}

type Spec struct {
	Name   string
	Place  string
	Size   string
	SSHKey string
}

type Created struct {
	ID string
	IP string
}

type Provider interface {
	Places(ctx context.Context) ([]Place, error)
	Sizes(ctx context.Context, place string) ([]Size, error)
	Create(ctx context.Context, spec Spec) (Created, error)
}

var Names = []string{"hetzner", "digitalocean", "vultr", "linode", "scaleway", "upcloud"}

var envVars = map[string]string{
	"hetzner":      "HCLOUD_TOKEN",
	"digitalocean": "DIGITALOCEAN_ACCESS_TOKEN",
	"vultr":        "VULTR_API_KEY",
	"linode":       "LINODE_TOKEN",
	"scaleway":     "SCW_SECRET_KEY",
	"upcloud":      "UPCLOUD_TOKEN",
}

func EnvVar(name string) string {
	return envVars[strings.ToLower(strings.TrimSpace(name))]
}

func New(name, token string) (Provider, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("empty provider token")
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "hetzner":
		return &hetzner{token: token, baseURL: hetznerBaseURL}, nil
	case "digitalocean":
		return &digitalocean{token: token, baseURL: digitaloceanBaseURL}, nil
	case "vultr":
		return &vultr{token: token, baseURL: vultrBaseURL}, nil
	case "linode":
		return &linode{token: token, baseURL: linodeBaseURL}, nil
	case "scaleway":
		return &scaleway{token: token, baseURL: scalewayBaseURL}, nil
	case "upcloud":
		return &upcloud{token: token, baseURL: upcloudBaseURL}, nil
	}
	return nil, fmt.Errorf("unknown provider %q: choose one of %s", name, strings.Join(Names, ", "))
}

var (
	httpClient = &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	pollInterval = 2 * time.Second
	pollTimeout  = 2 * time.Minute
)

type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	if e.body == "" {
		return fmt.Sprintf("The server provider said no (code %d)", e.status)
	}
	return fmt.Sprintf("The server provider said no (code %d): %s", e.status, e.body)
}

func doBearer(ctx context.Context, method, url, token string, in, out any) error {
	return doJSON(ctx, method, url, map[string]string{"Authorization": "Bearer " + token}, in, out)
}

func doJSON(ctx context.Context, method, url string, headers map[string]string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", build.Name+"/"+build.Version)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	secrets := authSecrets(headers)
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("Could not reach the server provider: %w", scrubError(err, secrets))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("The server provider sent an answer %s could not read: %w", build.Name, scrubError(err, secrets))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &apiError{status: resp.StatusCode, body: parseErrorBody(raw, secrets)}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("The server provider sent an answer %s could not read: %w", build.Name, scrubError(err, secrets))
		}
	}
	return nil
}

func authSecrets(headers map[string]string) []string {
	var secrets []string
	for k, v := range headers {
		if !strings.EqualFold(k, "Authorization") && !strings.EqualFold(k, "X-Auth-Token") {
			continue
		}
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		secrets = append(secrets, trimmed)
		if token := bearerToken(trimmed); token != "" {
			secrets = append(secrets, token)
		}
	}
	return secrets
}

func bearerToken(header string) string {
	if len(header) <= 7 || !strings.EqualFold(header[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(header[7:])
}

func scrubSecrets(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}

type scrubbedError struct {
	msg   string
	cause error
}

func (e *scrubbedError) Error() string { return e.msg }
func (e *scrubbedError) Unwrap() error { return e.cause }

func scrubError(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	clean := cleanErrorText(msg, secrets)
	if clean == msg {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return &scrubbedError{msg: clean, cause: context.Canceled}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &scrubbedError{msg: clean, cause: context.DeadlineExceeded}
	}
	return errors.New(clean)
}

func cleanErrorText(text string, secrets []string) string {
	text = scrubSecrets(strings.TrimSpace(text), secrets)
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	text = scrubSecrets(strings.TrimSpace(text), secrets)
	return truncateRunes(text, maxErrorRunes)
}

func truncateRunes(text string, limit int) string {
	count := 0
	for i := range text {
		if count == limit {
			return text[:i]
		}
		count++
	}
	return text
}

func parseErrorBody(raw []byte, secrets []string) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	if msg := errorMessageFromJSON(raw); msg != "" {
		text = msg
	}
	return cleanErrorText(text, secrets)
}

func errorMessageFromJSON(raw []byte) string {
	var flat struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &flat) != nil {
		return ""
	}
	if flat.Message != "" {
		return flat.Message
	}
	if len(flat.Errors) > 0 && flat.Errors[0].Reason != "" {
		return flat.Errors[0].Reason
	}
	switch e := flat.Error.(type) {
	case string:
		return e
	case map[string]any:
		if msg, ok := e["message"].(string); ok && msg != "" {
			return msg
		}
		if msg, ok := e["error_message"].(string); ok && msg != "" {
			return msg
		}
	}
	return ""
}

func keyMaterial(pub string) string {
	fields := strings.Fields(pub)
	if len(fields) < 2 {
		return strings.TrimSpace(pub)
	}
	return fields[0] + " " + fields[1]
}

func sameKey(a, b string) bool {
	ma, mb := keyMaterial(a), keyMaterial(b)
	return ma != "" && ma == mb
}

func keyLabel(pub string) string {
	sum := sha256.Sum256([]byte(keyMaterial(pub)))
	return build.Name + "-" + hex.EncodeToString(sum[:4])
}

type pricedSize struct {
	size  Size
	price float64
}

func sortPricedSizes(list []pricedSize) []Size {
	slices.SortFunc(list, func(a, b pricedSize) int {
		return cmp.Or(cmp.Compare(a.price, b.price), cmp.Compare(a.size.ID, b.size.ID))
	})
	sizes := make([]Size, len(list))
	for i, item := range list {
		sizes[i] = item.size
	}
	return sizes
}

const (
	maxPollErrors = 5
	maxErrorRunes = 200
	maxPages      = 20
)

func waitIP(ctx context.Context, ip string, poll func(context.Context) (string, error)) (string, error) {
	if ip != "" && ip != "0.0.0.0" {
		return ip, nil
	}
	deadline := time.Now().Add(pollTimeout)
	errs := 0
	for {
		ip, err := poll(ctx)
		if err == nil && ip != "" && ip != "0.0.0.0" {
			return ip, nil
		}
		if err == nil {
			errs = 0
		}
		if err != nil {
			errs++
		}
		if err != nil && (ctx.Err() != nil || errs >= maxPollErrors) {
			return "", err
		}
		if err != nil && time.Now().After(deadline) {
			return "", err
		}
		if time.Now().After(deadline) {
			return "", errors.New("timed out waiting for server IP address")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func formatSpec(vcpu, ramMB, diskGB int) string {
	return fmt.Sprintf("%d vCPU, %s RAM, %d GB disk", vcpu, formatRAM(ramMB), diskGB)
}

func formatRAM(ramMB int) string {
	if ramMB < 1024 {
		return fmt.Sprintf("%d MB", ramMB)
	}
	if ramMB%1024 == 0 {
		return fmt.Sprintf("%d GB", ramMB/1024)
	}
	return fmt.Sprintf("%.1f GB", float64(ramMB)/1024)
}
