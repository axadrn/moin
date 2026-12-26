package protocol

import (
	"net"
	"strings"
	"testing"
	"unicode"
)

func FuzzValidDomainNeverAcceptsIPsOrPathChars(f *testing.F) {
	seeds := []string{
		"example.com",
		"sub.example.co.uk",
		"xn--bcher-kva.example",
		"a-1.b-2.org",
		"127.0.0.1",
		"0.0.0.0",
		"192.168.1.1",
		"::1",
		"2001:db8::1",
		"[::1]",
		"localhost",
		"",
		".",
		"..",
		"../etc/passwd",
		"example.com/path",
		"example.com?a=1",
		"example.com#frag",
		"example.com:8080",
		"$evil.com",
		"'example.com'",
		"\"example.com\"",
		"`id`.com",
		"example.com\\x",
		"a b.com",
		"example.com\t",
		"example.com\n",
		"example.com\r\n",
		"Example.com",
		"example.COM",
		"-example.com",
		"example-.com",
		".example.com",
		"example.com.",
		"a..b.com",
		"a.123",
		"a.b",
		strings.Repeat("a", 64) + ".com",
		strings.Repeat("a.", 130) + "com",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, domain string) {
		if !ValidDomain(domain) {
			return
		}
		if len(domain) > 253 {
			t.Errorf("ValidDomain(%q) accepted length %d > 253", domain, len(domain))
		}
		if net.ParseIP(domain) != nil {
			t.Errorf("ValidDomain(%q) accepted an IP address", domain)
		}
		if len(strings.Split(domain, ".")) < 2 {
			t.Errorf("ValidDomain(%q) accepted fewer than 2 labels", domain)
		}
		if hasForbiddenDomainRune(domain) {
			t.Errorf("ValidDomain(%q) accepted forbidden character", domain)
		}
	})
}

func FuzzValidNameNeverAcceptsTraversalOrShellChars(f *testing.F) {
	seeds := []string{
		"a",
		"0",
		"web-1",
		"my-app-2",
		strings.Repeat("a", 63),
		strings.Repeat("a", 64),
		"",
		"-",
		"-a",
		"a-",
		"..",
		"../etc/passwd",
		"a/b",
		"a\\b",
		"a;id",
		"a|id",
		"a&id",
		"$(id)",
		"`id`",
		"a'b",
		"a\"b",
		"a b",
		"a\nb",
		"a\x00b",
		"Web-1",
		"my_app",
		"my.app",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		ok := ValidName(name)
		if (CheckName(name) == nil) != ok {
			t.Errorf("CheckName(%q) disagreed with ValidName=%t", name, ok)
		}
		if !ok {
			return
		}
		if len(name) == 0 || len(name) > 63 {
			t.Errorf("ValidName(%q) accepted length %d", name, len(name))
		}
		if !isLowerAlphaNum(name[0]) || !isLowerAlphaNum(name[len(name)-1]) {
			t.Errorf("ValidName(%q) did not start and end with alphanumeric", name)
		}
		if !onlyLowerNameBytes(name) {
			t.Errorf("ValidName(%q) accepted character outside [a-z0-9-]", name)
		}
	})
}

func TestValidDomainRejectsIPsAndInjectionChars(t *testing.T) {
	rejected := []string{
		"127.0.0.1",
		"10.0.0.1",
		"::1",
		"2001:db8::1",
		"[::1]",
		"localhost",
		"example.com/admin",
		"example.com?next=/",
		"example.com#section",
		"example.com:443",
		"$host.example.com",
		"a'b.example.com",
		"a\"b.example.com",
		"`id`.example.com",
		"a b.example.com",
		"example.com\nHost: evil.com",
		"Example.com",
		"sub.EXAMPLE.com",
		strings.Repeat("a.", 127) + "com",
	}
	for _, domain := range rejected {
		if ValidDomain(domain) {
			t.Errorf("ValidDomain(%q) = true, want false", domain)
		}
	}
}

func TestValidNameRejectsTraversalAndShellChars(t *testing.T) {
	rejected := []string{
		"",
		".",
		"..",
		"../app",
		"app/sub",
		"app\\sub",
		"-app",
		"app-",
		"App",
		"app_1",
		"app.1",
		"app;id",
		"app|id",
		"app&id",
		"$(id)",
		"`id`",
		"app'1",
		"app\"1",
		"app 1",
		"app\n1",
		"app\x001",
		strings.Repeat("a", 64),
	}
	for _, name := range rejected {
		if ValidName(name) {
			t.Errorf("ValidName(%q) = true, want false", name)
		}
		if CheckName(name) == nil {
			t.Errorf("CheckName(%q) = nil, want error", name)
		}
	}
}

func hasForbiddenDomainRune(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsUpper(r) {
			return true
		}
		if strings.ContainsRune("/?#:$'\"`\\", r) {
			return true
		}
	}
	return false
}

func isLowerAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func onlyLowerNameBytes(s string) bool {
	for i := range len(s) {
		if !isLowerAlphaNum(s[i]) && s[i] != '-' {
			return false
		}
	}
	return true
}
