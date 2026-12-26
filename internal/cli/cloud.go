package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var cloudThing = Thing{Name: "cloud", Does: "Manage " + cloudName + " monitoring, status pages, and heartbeats", Actions: []Action{
	{Reads: true, Does: "Show servers connected to " + cloudName + ", uptime, and your plan", Flags: []Flag{flagJSON}, Run: cloudList},
	{Name: "billing", Does: "Open billing or manage your subscription in the browser", Flags: []Flag{flagNoOpen, flagJSON}, Run: cloudBilling},
	{Name: "connect", Needs: []string{"server"}, Does: "Connect a server to " + cloudName + " (signs you in if needed)", Flags: []Flag{flagServer}, Run: cloudConnect},
	{Name: "disconnect", Needs: []string{"server"}, Confirm: "type", AnyServer: true, Does: "Disconnect a server from " + cloudName, Flags: []Flag{flagServer, flagYes}, Run: cloudDisconnect},
	{Name: "logout", Does: "Sign this computer out of " + cloudName, Run: cloudLogout},
	{Name: "status", Reads: true, Does: "List public status pages in " + cloudName, Flags: []Flag{flagJSON}, Run: cloudStatusList},
	{Name: "status add", Args: "<slug>", Asks: []Ask{{"Short name for the link, like my-app?", ""}}, Does: "Create or update a public status page", Flags: []Flag{
		{"title", "<title>", "title shown on the status page"},
		{"domains", "<a,b>", "comma-separated domains shown on the status page"},
		{"off", "", "keep the status page unpublished"},
		{"on", "", "publish the status page again"},
		flagJSON,
	}, Run: cloudStatusAdd},
	{Name: "status rm", Args: "<slug>", Asks: []Ask{{"Which status page?", ""}}, Confirm: "simple", Does: "Remove a public status page", Flags: []Flag{flagYes}, Run: cloudStatusRemove},
	{Name: "heartbeat", Reads: true, Does: "List cron heartbeats in " + cloudName, Flags: []Flag{flagJSON}, Run: cloudHeartbeatList},
	{Name: "heartbeat add", Args: "<name>", Asks: []Ask{{"Name for this heartbeat, like nightly-job?", ""}}, Does: "Create a cron heartbeat and print its ping URL", Flags: []Flag{
		{"every", "<1h>", "how often the job must ping, like 1h or 1d"},
		{"grace", "<5m>", "grace period before alerting, like 5m"},
		flagJSON,
	}, Run: cloudHeartbeatAdd},
	{Name: "heartbeat rm", Args: "<name>", Asks: []Ask{{"Which heartbeat?", ""}}, Confirm: "simple", Does: "Remove a cron heartbeat", Flags: []Flag{flagYes}, Run: cloudHeartbeatRemove},
}}

const cloudName = build.Name + " cloud"

type cloudSession struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func cloudSessionFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "cloud.json"), nil
}

var errNotSignedIn = fmt.Errorf("this computer is not signed in to %s. `%s cloud connect --server <server>` signs it in", cloudName, build.Name)

var errSessionEnded = fmt.Errorf("your session at %s ended. `%s cloud connect --server <server>` signs this computer in again", cloudName, build.Name)

func loadCloudSession() (cloudSession, error) {
	var session cloudSession
	file, err := cloudSessionFile()
	if err != nil {
		return session, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return session, errNotSignedIn
	}
	if err != nil {
		return session, err
	}
	if err := json.Unmarshal(data, &session); err != nil {
		return session, fmt.Errorf("%s: %w. Remove it and sign in again with `%s cloud connect --server <server>`", file, err, build.Name)
	}
	if session.URL != build.CloudURL() || session.Token == "" {
		return session, errNotSignedIn
	}
	return session, nil
}

func saveCloudSession(session cloudSession) error {
	file, err := cloudSessionFile()
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "cloud.json.tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tempName, file)
}

var cloudClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (session cloudSession) call(ctx context.Context, method, path string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, session.URL+path, reader)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", build.Name+"/"+build.Version)
	if session.Token != "" {
		request.Header.Set("Authorization", "Bearer "+session.Token)
	}
	response, err := cloudClient.Do(request)
	if err != nil {
		return 0, fmt.Errorf("%s at %s: %w", cloudName, session.URL, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized && session.Token != "" {
		return response.StatusCode, errSessionEnded
	}
	if response.StatusCode/100 != 2 {
		return response.StatusCode, cloudHTTPError(response)
	}
	if out != nil && response.StatusCode != http.StatusAccepted && response.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out); err != nil {
			return response.StatusCode, errors.New(cloudName + " sent an answer " + build.Name + " cannot read. Try again")
		}
	}
	return response.StatusCode, nil
}

func cloudHTTPError(response *http.Response) error {
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 300))
	text := strings.TrimSpace(string(answer))
	if response.StatusCode == http.StatusNotFound && (text == "" || text == "404 page not found" || isHTMLResponse(response.Header.Get("Content-Type"), text)) {
		return fmt.Errorf("%s does not support this command yet. Check `%s update` or try again later", cloudName, build.Name)
	}
	if !isHTMLResponse(response.Header.Get("Content-Type"), text) && text != "" {
		return fmt.Errorf("%s could not do that: %s", cloudName, text)
	}
	switch {
	case response.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s does not support this command yet. Check `%s update` or try again later", cloudName, build.Name)
	case response.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%s is having trouble right now (error %d). Try again in a moment", cloudName, response.StatusCode)
	default:
		return fmt.Errorf("%s could not do that (error %d). Try again", cloudName, response.StatusCode)
	}
}

func isHTMLResponse(contentType, body string) bool {
	if strings.Contains(strings.ToLower(contentType), "text/html") {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(body))
	return strings.HasPrefix(lower, "<!") || strings.HasPrefix(lower, "<html")
}

func cloudLog(c *Call) io.Writer {
	if c.JSON() {
		return colors(os.Stderr)
	}
	return c.Stdout
}

func cloudCall(ctx context.Context, stdin io.Reader, out io.Writer, method, path string, body, result any) (int, error) {
	session, err := loadCloudSession()
	status := 0
	if err == nil {
		status, err = session.call(ctx, method, path, body, result)
	}
	if errors.Is(err, errNotSignedIn) || errors.Is(err, errSessionEnded) {
		if _, asks := onTerminal(ctx); !asks && !isTerminal(stdin) {
			return 0, fmt.Errorf("this computer is not signed in to %s. Sign in on a terminal first: run this command there once", cloudName)
		}
		if session, err = cloudSignIn(ctx, out); err != nil {
			return 0, err
		}
		status, err = session.call(ctx, method, path, body, result)
	}
	return status, err
}

var (
	signInPoll    = 2 * time.Second
	signInTimeout = 10 * time.Minute
)

func cloudSignIn(ctx context.Context, out io.Writer) (cloudSession, error) {
	session := cloudSession{URL: build.CloudURL()}
	var login struct {
		Secret string `json:"secret"`
		Code   string `json:"code"`
		URL    string `json:"url"`
	}
	if _, err := session.call(ctx, http.MethodPost, "/api/cli/login", nil, &login); err != nil {
		return session, err
	}
	step(out, "Sign in to %s in the browser, and allow the code %s: %s", cloudName, terminal.Bold.Render(login.Code), login.URL)
	if strings.HasPrefix(login.URL, session.URL+"/") {
		openBrowser(login.URL)
	}

	token, err := waitCloudSignIn(ctx, session, login.Secret)
	if err != nil {
		return session, err
	}
	session.Token = token
	if err := saveCloudSession(session); err != nil {
		return session, err
	}
	done(out, "Signed in to %s", cloudName)
	return session, nil
}

func waitCloudSignIn(ctx context.Context, session cloudSession, secret string) (string, error) {
	waitCtx, cancel := context.WithTimeout(ctx, signInTimeout)
	defer cancel()
	ticker := time.NewTicker(signInPoll)
	defer ticker.Stop()
	var answer struct {
		Token string `json:"token"`
	}
	for waitCtx.Err() == nil {
		status, err := session.call(waitCtx, http.MethodPost, "/api/cli/login/finish", map[string]string{"secret": secret}, &answer)
		if status == http.StatusGone {
			return "", errors.New("the sign-in ran out after 10 minutes. Run it again")
		}
		if err == nil && status == http.StatusOK {
			return answer.Token, nil
		}
		if err != nil && ctx.Err() == nil && status != 0 && status < http.StatusInternalServerError {
			return "", err
		}
		select {
		case <-waitCtx.Done():
		case <-ticker.C:
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", errors.New("the sign-in ran out after 10 minutes. Run it again")
}

func openBrowser(address string) {
	if !strings.HasPrefix(address, "https://") && !strings.HasPrefix(address, "http://") {
		return
	}
	if os.Getenv("SSH_CONNECTION") != "" {
		return
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", address)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
		command = exec.Command("xdg-open", address)
	}
	if command.Start() == nil {
		go func() { _ = command.Wait() }()
	}
}

func cloudBilling(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	stdout := c.Stdout
	session, err := loadCloudSession()
	if err != nil {
		return err
	}
	var answer struct {
		URL string `json:"url"`
	}
	if _, err := session.call(ctx, http.MethodPost, "/api/cloud/billing", nil, &answer); err != nil {
		return err
	}
	if !strings.HasPrefix(answer.URL, "https://") && !strings.HasPrefix(answer.URL, "http://") {
		return errors.New(cloudName + " sent an answer " + build.Name + " cannot read. Try again")
	}
	if c.JSON() {
		return printJSON(stdout, answer)
	}
	fmt.Fprintln(stdout, answer.URL)
	if !c.On("no-open") {
		openBrowser(answer.URL)
	}
	return nil
}

type cloudOutage struct {
	Server    string     `json:"server"`
	Domain    string     `json:"domain,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Active    bool       `json:"active"`
}

type cloudUptime struct {
	H24 float64 `json:"24h"`
	D7  float64 `json:"7d"`
	D30 float64 `json:"30d"`
	D90 float64 `json:"90d"`
}

type cloudDomain struct {
	Name       string       `json:"name"`
	State      string       `json:"state"`
	OK         bool         `json:"ok"`
	CheckedAt  *time.Time   `json:"checked_at,omitempty"`
	Checked    string       `json:"checked,omitempty"`
	StatusCode int          `json:"status_code,omitempty"`
	Uptime     *cloudUptime `json:"uptime,omitempty"`
}

type cloudServer struct {
	Name     string        `json:"name"`
	OK       bool          `json:"ok"`
	Silent   bool          `json:"silent,omitempty"`
	State    string        `json:"state,omitempty"`
	Reported string        `json:"reported,omitempty"`
	Version  string        `json:"version,omitempty"`
	Apps     int           `json:"apps,omitempty"`
	Domains  []cloudDomain `json:"domains,omitempty"`
}

type cloudBackup struct {
	ID       string    `json:"id"`
	Server   string    `json:"server"`
	App      string    `json:"app"`
	Database string    `json:"database"`
	Size     int64     `json:"size"`
	At       time.Time `json:"at"`
}

type cloudStatusPage struct {
	Slug    string    `json:"slug"`
	Title   string    `json:"title"`
	Domains []string  `json:"domains"`
	Enabled bool      `json:"enabled"`
	Created time.Time `json:"created"`
}

type cloudHeartbeat struct {
	Name         string    `json:"name"`
	EverySeconds int       `json:"every_seconds"`
	GraceSeconds int       `json:"grace_seconds"`
	LastPing     time.Time `json:"last_ping,omitzero"`
	Down         bool      `json:"down"`
	DownSince    time.Time `json:"down_since,omitzero"`
	Created      time.Time `json:"created"`
}

type cloudWorkspace struct {
	Mail              string            `json:"mail"`
	Status            string            `json:"status"`
	Plan              string            `json:"plan"`
	TrialEnds         *time.Time        `json:"trial_ends,omitempty"`
	PaidUntil         *time.Time        `json:"paid_until,omitempty"`
	TrialDaysLeft     int               `json:"trial_days_left,omitempty"`
	Billing           string            `json:"billing"`
	Storage           int64             `json:"storage"`
	StorageLimit      int64             `json:"storage_limit"`
	StorageBytes      int64             `json:"storage_bytes"`
	StorageLimitBytes int64             `json:"storage_limit_bytes"`
	KeepBackups       int               `json:"keep_backups"`
	Servers           []cloudServer     `json:"servers"`
	Outages           []cloudOutage     `json:"outages"`
	Backups           []cloudBackup     `json:"backups"`
	StatusPages       []cloudStatusPage `json:"status_pages"`
	Heartbeats        []cloudHeartbeat  `json:"heartbeats"`
}

func trialDaysLeft(space cloudWorkspace, now time.Time) int {
	if space.Status == "paid" || space.TrialEnds == nil || !space.TrialEnds.After(now) {
		return 0
	}
	return int((space.TrialEnds.Sub(now) + 24*time.Hour - 1) / (24 * time.Hour))
}

func cloudConnect(ctx context.Context, c *Call) error {
	server, stdout := c.Server(), c.Stdout
	var cloud daemon.Cloud
	if _, err := cloudCall(ctx, c.Stdin, stdout, http.MethodPost, "/api/cloud/servers", map[string]string{"name": server}, &cloud); err != nil {
		return err
	}
	if err := sendJSON(ctx, server, cloud, "cloud", "connect"); err != nil {
		return fmt.Errorf("%s waits for %s, but the server did not take its address and token: %w. Run it again", cloudName, server, err)
	}
	done(stdout, "%s reports to %s every minute", server, cloudName)
	hint(stdout, "See it with", build.Name+" cloud")
	return nil
}

func cloudDisconnectServers(ctx context.Context) ([]string, map[string]bool, error) {
	servers, err := loadServers()
	if err != nil {
		return nil, nil, err
	}
	local := make(map[string]bool, len(servers))
	for _, name := range servers {
		local[name] = true
	}
	session, err := loadCloudSession()
	if err != nil {
		return servers, local, nil
	}
	var space cloudWorkspace
	if _, err := session.call(ctx, http.MethodGet, "/api/cloud", nil, &space); err != nil {
		return servers, local, nil
	}
	for _, server := range space.Servers {
		if !slices.Contains(servers, server.Name) {
			servers = append(servers, server.Name)
		}
	}
	return servers, local, nil
}

func pickDisconnectServer(ctx context.Context, c *Call) (string, error) {
	if server := c.Server(); server != "" {
		return server, nil
	}
	servers, local, err := cloudDisconnectServers(ctx)
	if err != nil {
		return "", err
	}
	if len(servers) == 0 {
		return "", fmt.Errorf("no server yet. Add one: `%s server add <user@host>`", build.Name)
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return "", fmt.Errorf("%s %s needs --server. Type: `%s`. Yours: %s", build.Name, c.name, c.line("", "<server>", len(c.Args)), strings.Join(servers, ", "))
	}
	choices := make([]terminal.Choice, 0, len(servers))
	for _, name := range servers {
		hint := ""
		if !local[name] {
			hint = terminal.Muted.Render("only in " + cloudName)
		}
		choices = append(choices, terminal.Choice{Name: name, Hint: hint})
	}
	index, err := on.pick(ctx, "Which server?", choices, 0)
	if err != nil {
		return "", err
	}
	server := servers[index]
	c.set("server", server)
	step(on.out, "`%s`", c.line("", server, len(c.Args)))
	return server, nil
}

func cloudDisconnect(ctx context.Context, c *Call) error {
	server, err := pickDisconnectServer(ctx, c)
	if err != nil {
		return err
	}
	stdout := c.Stdout
	question := fmt.Sprintf("Disconnect %s from %s? Cloud reports, alerts, and cloud backups will stop (without your own backup bucket, scheduled backups stop too).", server, cloudName)
	if err := confirm(ctx, c.Yes(), question); err != nil {
		return err
	}
	status, err := cloudCall(ctx, c.Stdin, stdout, http.MethodDelete, "/api/cloud/servers/"+url.PathEscape(server), nil, nil)
	_, local := findServer(server)
	if status == http.StatusNotFound && !local {
		return fmt.Errorf("%s is not in %s", server, cloudName)
	}
	if err != nil && status != http.StatusNotFound {
		return err
	}
	if !local {
		done(stdout, "%s no longer reports to %s", server, cloudName)
		return nil
	}
	if err := sshRun(ctx, server, onServerLine("cloud", "disconnect"), nil, io.Discard, os.Stderr); err != nil {
		return fmt.Errorf("%s was removed from %s, but %s could not reach the server to turn off reporting: %w. Run `%s cloud disconnect --server %s` again when it is reachable", server, cloudName, build.Name, err, build.Name, server)
	}
	done(stdout, "%s no longer reports to %s", server, cloudName)
	return nil
}

func cloudLogout(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	stdout := c.Stdout
	session, err := loadCloudSession()
	if errors.Is(err, errNotSignedIn) {
		fmt.Fprintln(stdout, "This computer is not signed in to "+cloudName+".")
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := session.call(ctx, http.MethodPost, "/api/cli/logout", nil, nil); err != nil && !errors.Is(err, errSessionEnded) {
		return fmt.Errorf("could not sign out at %s: %w. Your local session stays so you can retry `%s cloud logout` when %s is reachable", cloudName, err, build.Name, cloudName)
	}
	file, err := cloudSessionFile()
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil {
		return err
	}
	done(stdout, "This computer is signed out of %s. Your servers keep reporting", cloudName)
	return nil
}

type serverCloud struct {
	Server string `json:"server"`
	Cloud  bool   `json:"cloud"`
	Error  string `json:"error,omitempty"`
}

func loadCloudWorkspace(ctx context.Context) *cloudWorkspace {
	session, err := loadCloudSession()
	if err != nil {
		return nil
	}
	space := &cloudWorkspace{}
	if _, err := session.call(ctx, http.MethodGet, "/api/cloud", nil, space); err != nil {
		printError(os.Stderr, err)
		return nil
	}
	space.TrialDaysLeft = trialDaysLeft(*space, time.Now())
	if space.Outages == nil {
		space.Outages = []cloudOutage{}
	}
	if space.Backups == nil {
		space.Backups = []cloudBackup{}
	}
	if space.StatusPages == nil {
		space.StatusPages = []cloudStatusPage{}
	}
	if space.Heartbeats == nil {
		space.Heartbeats = []cloudHeartbeat{}
	}
	if space.StorageBytes == 0 {
		space.StorageBytes = space.Storage
	}
	if space.StorageLimitBytes == 0 {
		space.StorageLimitBytes = space.StorageLimit
	}
	return space
}

func cloudList(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	list, err := loadServers()
	if err != nil {
		return err
	}
	servers := []serverCloud{}
	toCloud := ""
	for _, row := range askServers(ctx, list) {
		server := serverCloud{Server: row.server, Cloud: row.status.Cloud}
		if row.err != nil {
			server.Error = row.err.Error()
		}
		if server.Cloud {
			toCloud = row.server
		}
		servers = append(servers, server)
	}
	space := loadCloudWorkspace(ctx)
	if c.JSON() {
		return printJSON(stdout, struct {
			Servers []serverCloud   `json:"servers"`
			Cloud   *cloudWorkspace `json:"cloud"`
		}{servers, space})
	}
	if len(servers) == 0 {
		noServers(stdout)
	} else {
		printCloudServers(stdout, servers)
	}
	switch {
	case space != nil:
		fmt.Fprintln(stdout)
		printCloud(stdout, *space)
	case toCloud != "":
		fmt.Fprintln(stdout)
		hint(stdout, "Sign in to see your plan of "+cloudName+":", build.Name+" cloud connect --server "+toCloud)
	}
	return nil
}

func printCloudServers(stdout io.Writer, servers []serverCloud) {
	rows := [][]string{}
	for _, server := range servers {
		if server.Error != "" {
			rows = append(rows, []string{terminal.Bold.Render(server.Server), terminal.Muted.Render(server.Error)})
			continue
		}
		cloud := terminal.Warning.Render(daemon.NoCloud)
		if server.Cloud {
			cloud = cloudName
		}
		rows = append(rows, []string{terminal.Bold.Render(server.Server), cloud})
	}
	table(stdout, []string{"SERVER", "CLOUD"}, rows)
}

func printCloud(stdout io.Writer, space cloudWorkspace) {
	plan := state.CloudPlanLabel(state.CloudView{
		Plan:          space.Plan,
		Status:        space.Status,
		TrialDaysLeft: space.TrialDaysLeft,
	})
	fmt.Fprintln(stdout, terminal.Bold.Render(cloudName)+"  "+space.Mail+"  "+terminal.Muted.Render(plan))
	if space.Status == "paid" || space.Storage > 0 {
		fmt.Fprintln(stdout, terminal.Muted.Render("Backups: "+human.Size(float64(space.Storage))+" of "+human.Size(float64(space.StorageLimit))))
	}
	if space.Billing != "" {
		fmt.Fprintln(stdout, terminal.Muted.Render("Billing: "+space.Billing))
	}
	if rows := cloudDomainRows(space.Servers); len(rows) > 0 {
		fmt.Fprintln(stdout)
		table(stdout, []string{"DOMAIN", "SERVER", "STATE", "30D UPTIME"}, rows)
	}
	now := time.Now()
	for _, outage := range space.Outages {
		if !outage.Active {
			continue
		}
		fmt.Fprintln(stdout, terminal.Warn(formatOutage(outage, now)))
	}
}

func cloudDomainRows(servers []cloudServer) [][]string {
	var rows [][]string
	for _, server := range servers {
		for _, domain := range server.Domains {
			if domain.Uptime == nil {
				continue
			}
			rows = append(rows, []string{
				terminal.Bold.Render(domain.Name),
				terminal.Muted.Render(server.Name),
				formatDomainState(domain),
				human.Uptime(domain.Uptime.D30),
			})
		}
	}
	return rows
}

func formatDomainState(domain cloudDomain) string {
	switch {
	case domain.OK:
		return terminal.Success.Render(domain.State)
	case strings.HasPrefix(domain.State, "down"):
		return terminal.Danger.Render(domain.State)
	default:
		return terminal.Muted.Render(domain.State)
	}
}

func formatOutage(outage cloudOutage, now time.Time) string {
	line := state.CloudOutageTarget(outage.Server, outage.Domain)
	if outage.Reason != "" {
		line += ": " + outage.Reason
	}
	if !outage.StartedAt.IsZero() {
		line += " (" + human.Ago(outage.StartedAt, now) + ")"
	}
	return line
}
