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

var alertThing = Thing{Name: "alert", Does: "Where alerts go", Actions: []Action{
	{Does: "Where alerts go", Flags: []Flag{flagServer, flagJSON}, Run: alerts},
	{Name: "add", Args: "<kind>", Does: "telegram, slack, discord, webhook or email", Flags: []Flag{
		{"token", "<bot-token>", "the token of your Telegram bot"},
		{"chat-id", "<id>", "the Telegram chat the alerts go to, found for you on a terminal"},
		{"url", "<url>", "the webhook URL of Slack, Discord or your own"},
		{"to", "<address>", "the address the emails go to"},
		{"smtp", "<host:port>", "the SMTP server that sends the emails, like smtp.example.com:587"},
		{"user", "<user>", "the user at the SMTP server"},
		{"from", "<address>", "who the emails are from, when the user is not an address"},
		flagServer,
	}, Run: addAlert},
	{Name: "rm", Args: "<n>", Does: "Remove one", Flags: []Flag{flagServer, flagYes}, Run: removeAlert},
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
	destination := alert.Destination{Token: c.Flag("token"), ChatID: c.Flag("chat-id"), URL: c.Flag("url"), To: c.Flag("to"), SMTP: c.Flag("smtp"), User: c.Flag("user"), From: c.Flag("from")}
	server, rest, err := serverFlags(ctx, c, 1)
	if err != nil {
		return err
	}
	if len(rest) == 1 {
		destination.Kind = rest[0]
	}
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
	flag  string
	value *string
}

func alertValues(destination *alert.Destination) []alertValue {
	switch destination.Kind {
	case "telegram":
		return []alertValue{{"token", &destination.Token}, {"chat-id", &destination.ChatID}}
	case "email":
		return []alertValue{{"to", &destination.To}, {"smtp", &destination.SMTP}, {"user", &destination.User}}
	}
	return []alertValue{{"url", &destination.URL}}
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
	if destination.Kind == "" {
		var kinds []terminal.Choice
		for _, kind := range alertKinds {
			kinds = append(kinds, terminal.Choice{Name: kind})
		}
		index, err := on.pick(ctx, "Where do alerts go?", kinds, 0)
		if err != nil {
			return err
		}
		destination.Kind = alertKinds[index]
	}
	if !slices.Contains(alertKinds, destination.Kind) {
		return fmt.Errorf("alerts go to %s, not %s", strings.Join(alertKinds, ", "), destination.Kind)
	}
	for _, each := range alertValues(destination) {
		if *each.value != "" {
			continue
		}
		question := "The " + each.flag + " for " + destination.Kind + ":"
		var answer string
		var err error
		switch each.flag {
		case "token":
			answer, err = on.secret(ctx, question)
		case "chat-id":
			answer, err = telegramChat(ctx, on, destination.Token)
		default:
			answer, err = on.input(ctx, question, "")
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
	return strconv.FormatInt(chat.ID, 10), nil
}

func removeAlert(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	server, rest, err := serverFlags(ctx, c, 1)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return c.wrong()
	}
	number := rest[0]
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove alert %s from %s?", number, server)); err != nil {
		return err
	}
	if err := sshRun(ctx, server, hereLine("alerts", "rm", number), nil, io.Discard, os.Stderr); err != nil {
		return err
	}
	done(stdout, "Removed alert %s from %s", number, server)
	return nil
}
