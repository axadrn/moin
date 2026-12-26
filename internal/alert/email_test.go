package alert

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"syscall"
	"testing"
)

type mailbox struct {
	address     string
	startTLS    bool
	implicit    bool
	failQuit    bool
	certificate tls.Certificate

	mu   sync.Mutex
	said []string
}

func newMailbox(t *testing.T, startTLS, implicit bool) *mailbox {
	t.Helper()
	web := httptest.NewTLSServer(nil)
	t.Cleanup(web.Close)
	emailRoots = x509.NewCertPool()
	emailRoots.AddCert(web.Certificate())
	t.Cleanup(func() { emailRoots = nil })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	box := &mailbox{address: listener.Addr().String(), startTLS: startTLS, implicit: implicit, certificate: web.TLS.Certificates[0]}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			box.talk(connection)
		}
	}()
	return box
}

func (b *mailbox) talk(connection net.Conn) {
	defer connection.Close()
	encrypted := false
	if b.implicit {
		connection = tls.Server(connection, &tls.Config{Certificates: []tls.Certificate{b.certificate}})
		encrypted = true
	}
	text := textproto.NewConn(connection)
	_ = text.PrintfLine("220 mailbox")
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		b.keep(line)
		verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
		switch {
		case verb == "EHLO" && b.startTLS && !encrypted:
			_ = text.PrintfLine("250-mailbox\r\n250 STARTTLS")
		case verb == "EHLO" && encrypted:
			_ = text.PrintfLine("250-mailbox\r\n250 AUTH PLAIN")
		case verb == "STARTTLS":
			_ = text.PrintfLine("220 go ahead")
			text = textproto.NewConn(tls.Server(connection, &tls.Config{Certificates: []tls.Certificate{b.certificate}}))
			encrypted = true
		case verb == "AUTH":
			_ = text.PrintfLine("235 welcome")
		case verb == "DATA":
			_ = text.PrintfLine("354 send it")
			lines, _ := text.ReadDotLines()
			b.keep(lines...)
			_ = text.PrintfLine("250 taken")
		case verb == "QUIT" && b.failQuit:
			_ = text.PrintfLine("421 bye")
			return
		case verb == "QUIT":
			_ = text.PrintfLine("221 bye")
			return
		default:
			_ = text.PrintfLine("250 ok")
		}
	}
}

func (b *mailbox) keep(lines ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.said = append(b.said, lines...)
}

func (b *mailbox) line(prefix string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range b.said {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			return rest
		}
	}
	return ""
}

func TestSendEmailNeedsStartTLS(t *testing.T) {
	box := newMailbox(t, false, false)
	d := Destination{Kind: "email", To: "ada@example.com", SMTP: box.address, User: "alerts@example.com", Password: "secret-password"}
	err := Send(context.Background(), d, down)
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v, want one about STARTTLS", err)
	}
	box.mu.Lock()
	defer box.mu.Unlock()
	for _, line := range box.said {
		if !strings.HasPrefix(line, "EHLO") {
			t.Errorf("the client went on without TLS: %q", line)
		}
	}
}

func TestSenderControlStopsEmail(t *testing.T) {
	box := newMailbox(t, true, false)
	refuse := NewSender(func(string, string, syscall.RawConn) error { return errors.New("refused") })
	d := Destination{Kind: "email", To: "ada@example.com", SMTP: box.address, User: "alerts@example.com", Password: "secret-password"}
	if err := refuse.Send(context.Background(), d, down); err == nil {
		t.Error("the mail went out past the control")
	}
	if box.line("EHLO") != "" {
		t.Error("the sender connected past the control")
	}
}

func TestSendEmailIgnoresQuitError(t *testing.T) {
	box := newMailbox(t, true, false)
	box.failQuit = true
	d := Destination{Kind: "email", To: "ada@example.com", SMTP: box.address, User: "alerts@example.com", Password: "secret-password"}
	if err := Send(context.Background(), d, down); err != nil {
		t.Fatalf("Send = %v, want nil after DATA accepted", err)
	}
	if box.line("To: ") != d.To {
		t.Errorf("message was not delivered: To = %q", box.line("To: "))
	}
}

func TestCheckEmail(t *testing.T) {
	good := Destination{Kind: "email", To: "ada@example.com", SMTP: "smtp.example.com:587", User: "alerts@example.com", Password: "x"}
	if err := Check(good); err != nil {
		t.Errorf("Check(%+v) = %v", good, err)
	}
	bad := map[string]func(*Destination){
		"no password":             func(d *Destination) { d.Password = "" },
		"no port":                 func(d *Destination) { d.SMTP = "smtp.example.com" },
		"to with a name":          func(d *Destination) { d.To = "Ada <ada@example.com>" },
		"to with a second header": func(d *Destination) { d.To = "ada@example.com\r\nBcc: eve@example.com" },
		"user is no address":      func(d *Destination) { d.User = "apikey" },
		"from is no address":      func(d *Destination) { d.From = "alerts" },
	}
	for name, change := range bad {
		d := good
		change(&d)
		if err := Check(d); err == nil {
			t.Errorf("%s: Check = nil, want an error", name)
		}
	}
}
