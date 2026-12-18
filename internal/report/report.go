package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	neturl "net/url"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const Path = "/report"

type Report struct {
	Server       string   `json:"server"`
	Version      string   `json:"version"`
	EverySeconds int      `json:"every_seconds"`
	Apps         []App    `json:"apps"`
	Knocks       *Knocks  `json:"knocks,omitempty"`
	Alerts       []Alert  `json:"alerts,omitempty"`
	Problems     []string `json:"problems,omitempty"`
	Needs        []Need   `json:"needs,omitempty"`
}

type Need struct {
	Text    string `json:"text"`
	Command string `json:"command,omitempty"`
}

type Alert struct {
	Kind     string `yaml:"kind" json:"kind"`
	URL      string `yaml:"url,omitempty" json:"url,omitempty"`
	Token    string `yaml:"token,omitempty" json:"token,omitempty"`
	ChatID   string `yaml:"chat_id,omitempty" json:"chat_id,omitempty"`
	To       string `yaml:"to,omitempty" json:"to,omitempty"`
	SMTP     string `yaml:"smtp,omitempty" json:"smtp,omitempty"`
	User     string `yaml:"user,omitempty" json:"user,omitempty"`
	Password string `yaml:"password,omitempty" json:"password,omitempty"`
	From     string `yaml:"from,omitempty" json:"from,omitempty"`
	Secret   string `yaml:"secret,omitempty" json:"secret,omitempty"`
}

type Knocks struct {
	Today       int64            `json:"today"`
	Year        int64            `json:"year"`
	Total       int64            `json:"total"`
	TodayByName map[string]int64 `json:"today_by_name"`
}

type App struct {
	Name      string     `json:"name"`
	Release   int        `json:"release"`
	Running   bool       `json:"running"`
	Stopped   bool       `json:"stopped,omitempty"`
	Domains   []string   `json:"domains"`
	Databases []Database `json:"databases"`
}

type Database struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	LastCopy    time.Time `json:"last_copy,omitzero"`
	LastCheck   time.Time `json:"last_check,omitzero"`
	CheckOK     bool      `json:"check_ok"`
	CheckedCopy time.Time `json:"checked_copy,omitzero"`
	Checks      []Check   `json:"checks,omitempty"`
	Error       string    `json:"error,omitempty"`
}

type Check struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Copy  time.Time `json:"copy,omitzero"`
	Error string    `json:"error,omitempty"`
}

var client = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func Send(ctx context.Context, url, token string, r Report) error {
	if err := checkURL(url); err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(url, "/")+Path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", build.Name+"/"+build.Version)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 200))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		message := fmt.Sprintf("the watcher at %s answered HTTP %d", url, response.StatusCode)
		if text := strings.Join(strings.Fields(string(answer)), " "); text != "" {
			message += ": " + text
		}
		return errors.New(message)
	}
	return nil
}

func checkURL(address string) error {
	parsed, err := neturl.Parse(address)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("the watcher url %q is not a valid URL", address)
	}
	if parsed.Scheme == "https" || parsed.Scheme == "http" && PlainHTTP(parsed.Hostname()) {
		return nil
	}
	return fmt.Errorf("the watcher url %q must start with https:// (http:// only to this machine or a tailnet address)", address)
}

var tailnets = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

func PlainHTTP(host string) bool {
	if host == "localhost" {
		return true
	}
	addresses := []string{host}
	if _, err := netip.ParseAddr(host); err != nil {
		addresses, err = net.LookupHost(host)
		if err != nil || len(addresses) == 0 {
			return false
		}
	}
	for _, address := range addresses {
		ip, err := netip.ParseAddr(address)
		if err != nil {
			return false
		}
		ip = ip.Unmap()
		if !ip.IsLoopback() && !slices.ContainsFunc(tailnets, func(tailnet netip.Prefix) bool { return tailnet.Contains(ip) }) {
			return false
		}
	}
	return true
}
