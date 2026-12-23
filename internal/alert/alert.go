package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
)

type Destination = report.Alert

type Message struct {
	Event  string `json:"event"`
	Server string `json:"server"`
	App    string `json:"app"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	OK     bool   `json:"ok"`
}

var SignatureHeader = http.CanonicalHeaderKey("X-" + build.Name + "-Signature")

var telegramAPI = "https://api.telegram.org"

type Sender struct {
	client *http.Client
	dialer *net.Dialer
}

var plain = &Sender{
	client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: noRedirects},
	dialer: &net.Dialer{Timeout: 5 * time.Second},
}

func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func NewSender(control func(network, address string, conn syscall.RawConn) error) *Sender {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: control}
	transport := &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 5 * time.Second}
	return &Sender{client: &http.Client{Timeout: 10 * time.Second, Transport: transport, CheckRedirect: noRedirects}, dialer: dialer}
}

func Check(d Destination) error {
	switch d.Kind {
	case "telegram":
		if d.Token == "" || d.ChatID == "" {
			return errors.New("a telegram alert needs a token and a chat_id")
		}
		return checkTelegramToken(d.Token)
	case "slack", "discord", "webhook":
		return checkURL(d.URL)
	case "email":
		return checkEmail(d)
	}
	return fmt.Errorf("unknown alert kind %q: use telegram, slack, discord, webhook or email", d.Kind)
}

func checkTelegramToken(token string) error {
	if token == "" || strings.ContainsAny(token, "/?#") || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
		return errors.New("this is not a Telegram bot token")
	}
	return nil
}

func checkURL(address string) error {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" {
		return errors.New("the alert url is not a valid URL")
	}
	if parsed.Scheme == "https" || parsed.Scheme == "http" && report.PlainHTTP(parsed.Hostname()) {
		return nil
	}
	return errors.New("the alert url must start with https:// (http:// only to this machine)")
}

func Send(ctx context.Context, d Destination, m Message) error {
	return plain.Send(ctx, d, m)
}

func (s *Sender) Send(ctx context.Context, d Destination, m Message) error {
	if err := Check(d); err != nil {
		return err
	}
	switch d.Kind {
	case "telegram":
		body := map[string]any{"chat_id": d.ChatID, "text": telegramText(m), "parse_mode": "HTML", "disable_web_page_preview": true}
		return post(ctx, s.client, telegramAPI+"/bot"+d.Token+"/sendMessage", body, d.Token, "")
	case "slack":
		return post(ctx, s.client, d.URL, map[string]any{"text": slackText(m)}, d.URL, "")
	case "discord":
		body := map[string]any{"content": discordText(m), "allowed_mentions": map[string]any{"parse": []string{}}}
		return post(ctx, s.client, d.URL, body, d.URL, "")
	case "email":
		if err := s.sendEmail(ctx, d, m); err != nil {
			return errors.New(scrub(err.Error(), d.Password))
		}
		return nil
	}
	return post(ctx, s.client, d.URL, m, d.URL, d.Secret)
}

func post(ctx context.Context, client *http.Client, address string, body any, secret, signWith string) error {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(body); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, &buffer)
	if err != nil {
		return errors.New("the alert url is not valid")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", build.Name+"/"+build.Version)
	if signWith != "" {
		mac := hmac.New(sha256.New, []byte(signWith))
		mac.Write(buffer.Bytes())
		request.Header.Set(SignatureHeader, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	response, err := client.Do(request)
	if err != nil {
		return errors.New(scrub(err.Error(), secret))
	}
	defer response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return nil
	}
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 200))
	message := fmt.Sprintf("HTTP %d", response.StatusCode)
	if text := strings.Join(strings.Fields(string(answer)), " "); text != "" {
		message += ": " + text
	}
	return errors.New(scrub(message, secret))
}

func scrub(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "…")
}

func heading(m Message) string {
	if m.OK {
		return "🟢 " + m.Title
	}
	return "🔴 " + m.Title
}

func lines(m Message) []string {
	var out []string
	for line := range strings.SplitSeq(strings.TrimSpace(m.Text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	where := m.Server
	if m.App != "" {
		where += " · " + m.App
	}
	if where != "" {
		out = append(out, where)
	}
	return out
}

func telegramText(m Message) string {
	out := []string{"<b>" + html.EscapeString(heading(m)) + "</b>"}
	for _, line := range lines(m) {
		out = append(out, html.EscapeString(line))
	}
	return strings.Join(out, "\n")
}

func slackText(m Message) string {
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
	out := []string{"*" + escape(heading(m)) + "*"}
	for _, line := range lines(m) {
		out = append(out, escape(line))
	}
	return strings.Join(out, "\n")
}

func discordText(m Message) string {
	escape := strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`).Replace
	out := []string{"**" + escape(heading(m)) + "**"}
	for _, line := range lines(m) {
		out = append(out, escape(line))
	}
	return strings.Join(out, "\n")
}
