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
	"unicode/utf8"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/netutil"
)

type Destination struct {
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
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		DisableKeepAlives:   true,
	}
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
	if err := netutil.CheckHTTPSOrLocalhost(address); err != nil {
		return fmt.Errorf("the alert url %w", err)
	}
	return nil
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
		return post(ctx, s.client, telegramAPI+"/bot"+d.Token+"/sendMessage", body, d.Token, "", true)
	case "slack":
		return post(ctx, s.client, d.URL, map[string]any{"text": slackText(m)}, d.URL, "", false)
	case "discord":
		body := map[string]any{"content": discordText(m), "allowed_mentions": map[string]any{"parse": []string{}}}
		return post(ctx, s.client, d.URL, body, d.URL, "", false)
	case "email":
		if err := s.sendEmail(ctx, d, m); err != nil {
			return errors.New(scrub(err.Error(), d.Password))
		}
		return nil
	}
	return post(ctx, s.client, d.URL, m, d.URL, d.Secret, false)
}

func post(ctx context.Context, client *http.Client, address string, body any, secret, signWith string, echoBody bool) error {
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
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			err = urlErr.Err
		}
		return errors.New(scrub(err.Error(), secret))
	}
	defer response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return nil
	}
	if !echoBody {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return fmt.Errorf("HTTP %d", response.StatusCode)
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

const (
	maxTitleRunes    = 200
	maxTextRunes     = 1500
	maxTelegramRunes = 4095
	maxDiscordRunes  = 1999
)

func clipRunes(text string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}

func clipEscaped(raw string, limit int, escape func(string) string) string {
	escaped := escape(raw)
	if utf8.RuneCountInString(escaped) <= limit {
		return escaped
	}
	if limit <= 1 {
		return ""
	}
	var out strings.Builder
	used := 0
	for _, r := range raw {
		piece := escape(string(r))
		n := utf8.RuneCountInString(piece)
		if used+n > limit-1 {
			out.WriteRune('…')
			break
		}
		out.WriteString(piece)
		used += n
	}
	return out.String()
}

func heading(m Message) string {
	title := clipRunes(m.Title, maxTitleRunes)
	if m.OK {
		return "🟢 " + title
	}
	return "🔴 " + title
}

func lines(m Message) []string {
	var out []string
	for line := range strings.SplitSeq(clipRunes(strings.TrimSpace(m.Text), maxTextRunes), "\n") {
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
	head := "<b>" + html.EscapeString(heading(m)) + "</b>"
	body := lines(m)
	if len(body) == 0 {
		return head
	}
	budget := maxTelegramRunes - utf8.RuneCountInString(head) - 1
	return head + "\n" + clipEscaped(strings.Join(body, "\n"), budget, html.EscapeString)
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
	head := "**" + escape(heading(m)) + "**"
	body := lines(m)
	if len(body) == 0 {
		return head
	}
	budget := maxDiscordRunes - utf8.RuneCountInString(head) - 1
	return head + "\n" + clipEscaped(strings.Join(body, "\n"), budget, escape)
}
