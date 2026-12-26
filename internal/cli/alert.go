package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var alertThing = Thing{Name: "alert", Does: "Manage where server and app alerts are sent", Actions: []Action{
	{Reads: true, Does: "List alert destinations for your servers", Flags: []Flag{flagServer, flagJSON}, Run: alerts},
	{Name: "add", Args: "<telegram|slack|discord|webhook|email>", Asks: []Ask{{"Where do alerts go?", ""}}, Needs: []string{"server"}, Does: "Add an alert destination (Telegram, Slack, Discord, webhook, or email)", Flags: []Flag{
		{"token", "<bot-token>", "Telegram bot token"},
		{"chat-id", "<id>", "Telegram chat ID (detected automatically in a terminal)"},
		{"url", "<url>", "webhook URL for Slack, Discord, or a custom endpoint"},
		{"to", "<address>", "recipient email address"},
		{"smtp", "<host:port>", "SMTP server address, like smtp.example.com:587"},
		{"user", "<user>", "SMTP username"},
		{"from", "<address>", "sender email address (when different from the SMTP user)"},
		flagServer,
	}, Run: addAlert},
	{Name: "rm", Args: "<number>", Asks: []Ask{{"Which alert, by its number in " + build.Name + " alert?", ""}}, Needs: []string{"server"}, Confirm: "simple", Does: "Remove an alert destination by number", Flags: []Flag{flagServer, flagYes}, Run: removeAlert},
}}

func alerts(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []serverAlerts{}
	err := eachServer(ctx, c, []string{"alerts"}, func(server string, names []string) {
		if names == nil {
			names = []string{}
		}
		list = append(list, serverAlerts{Server: server, Alerts: names})
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		noServers(stdout)
		return nil
	}
	for _, each := range list {
		fmt.Fprintln(stdout, terminal.Heading(each.Server, ""))
		if len(each.Alerts) == 0 {
			note(stdout, "Alerts nobody yet: what goes wrong only shows in its log.")
		}
		for index, name := range each.Alerts {
			fmt.Fprintln(stdout, terminal.Item(strconv.Itoa(index+1)+"  "+name, ""))
		}
	}
	hint(stdout, "Add one with", build.Name+" alert add telegram --server "+listedServer(list[0].Server, len(list)))
	return nil
}

type serverAlerts struct {
	Server string   `json:"server"`
	Alerts []string `json:"alerts"`
}

func addAlert(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	destination := alert.Destination{Kind: c.Args[0], Token: c.Flag("token"), ChatID: c.Flag("chat-id"), URL: c.Flag("url"), To: c.Flag("to"), SMTP: c.Flag("smtp"), User: c.Flag("user"), From: c.Flag("from")}
	server := c.Server()
	var err error
	if on, ok := onTerminal(ctx); ok {
		err = askAlert(ctx, on, &destination)
	} else {
		err = checkAlert(destination)
	}
	if err != nil {
		return err
	}
	if destination.Kind == "email" {
		password, err := readSecret(ctx, stdin, "Password of "+destination.User+" at "+destination.SMTP+":")
		if err != nil {
			return err
		}
		if password == "" {
			return errors.New("no password, nothing changed. Type it when asked, or pipe it in")
		}
		destination.Password = password
	}
	if destination.Kind == "webhook" {
		destination.Secret = rand.Text()
	}
	if err := sendJSON(ctx, server, destination, "alerts", "add"); err != nil {
		return err
	}
	done(stdout, "A test alert went out. %s alerts %s from now on", server, destination.Kind)
	if destination.Secret != "" {
		fmt.Fprintln(stdout, "Its signing secret, shown only now: "+destination.Secret)
		fmt.Fprintln(stdout, "Every post carries "+alert.SignatureHeader+": sha256= and the hex HMAC-SHA256 of the body with it.")
	}
	return nil
}

var alertKinds = []string{"telegram", "slack", "discord", "webhook", "email"}

type alertValue struct {
	flag     string
	question string
	value    *string
}

func alertValues(destination *alert.Destination) []alertValue {
	switch destination.Kind {
	case "telegram":
		return []alertValue{
			{"token", "Telegram bot token:", &destination.Token},
			{"chat-id", "Telegram chat ID:", &destination.ChatID},
		}
	case "email":
		return []alertValue{
			{"to", "Send alerts to which email address?", &destination.To},
			{"smtp", "Which mail server, like smtp.example.com:587?", &destination.SMTP},
			{"user", "Mail server username:", &destination.User},
		}
	case "slack":
		return []alertValue{{"url", "Slack webhook URL:", &destination.URL}}
	case "discord":
		return []alertValue{{"url", "Discord webhook URL:", &destination.URL}}
	}
	return []alertValue{{"url", "Webhook URL:", &destination.URL}}
}

func checkAlert(destination alert.Destination) error {
	if !slices.Contains(alertKinds, destination.Kind) {
		return fmt.Errorf("name where alerts go: %s, like `%s alert add telegram --server my-server`", strings.Join(alertKinds, ", "), build.Name)
	}
	for _, each := range alertValues(&destination) {
		if *each.value == "" {
			return fmt.Errorf("%s alerts need --%s", destination.Kind, each.flag)
		}
	}
	return nil
}

func askAlert(ctx context.Context, on tty, destination *alert.Destination) error {
	if !slices.Contains(alertKinds, destination.Kind) {
		return fmt.Errorf("alerts go to %s, not %s", strings.Join(alertKinds, ", "), destination.Kind)
	}
	for _, each := range alertValues(destination) {
		if *each.value != "" {
			continue
		}
		var answer string
		var err error
		switch each.flag {
		case "token", "url":
			answer, err = on.secret(ctx, each.question)
			answer = strings.TrimSpace(answer)
		case "chat-id":
			answer, err = telegramChat(ctx, on, destination.Token)
		default:
			answer, err = on.input(ctx, each.question, "")
		}
		if err != nil {
			return err
		}
		if answer == "" {
			return fmt.Errorf("no %s, nothing changed", each.flag)
		}
		*each.value = answer
	}
	if destination.Kind == "email" && destination.From == "" {
		from, err := on.input(ctx, "From address, Enter skips:", "")
		if err != nil {
			return err
		}
		destination.From = from
	}
	return nil
}

func telegramChat(ctx context.Context, on tty, token string) (string, error) {
	bot, err := alert.TelegramBot(ctx, token)
	if err != nil {
		return "", err
	}
	step(on.out, "Send @%s a message now, or add it to your group or channel", bot)
	var chat alert.Chat
	err = task(on.out, "waiting for a message to @"+bot, func() (err error) {
		chat, err = alert.TelegramChat(ctx, token)
		return err
	})
	if err != nil {
		return "", err
	}
	done(on.out, "Found %s (%s)", chat.Name(), chat.Type)
	ok := &terminal.Confirm{Question: fmt.Sprintf("Send alerts to %s?", chat.Name())}
	if err := on.ask(ctx, ok); err != nil {
		return "", err
	}
	if !ok.Yes {
		return "", errReported
	}
	return strconv.FormatInt(chat.ID, 10), nil
}

func removeAlert(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	server, raw := c.Server(), c.Args[0]
	index, err := strconv.Atoi(raw)
	if err != nil || index < 1 {
		return fmt.Errorf("%q is not an alert number: see them with `%s alert --server %s`", raw, build.Name, server)
	}
	var names []string
	if err := sshJSON(ctx, server, []string{"alerts"}, nil, &names); err != nil {
		return err
	}
	if index > len(names) {
		return fmt.Errorf("there is no alert %d on %s: it has %d. See them with `%s alert --server %s`", index, server, len(names), build.Name, server)
	}
	number := strconv.Itoa(index)
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove alert %s (%s) from %s?", number, names[index-1], server)); err != nil {
		return err
	}
	if err := sshRun(ctx, server, onServerLine("alerts", "rm", number), nil, io.Discard, os.Stderr); err != nil {
		return err
	}
	done(stdout, "Removed alert %s (%s) from %s", number, names[index-1], server)
	return nil
}
