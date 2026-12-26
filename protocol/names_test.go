package protocol

import (
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for name, ok := range map[string]bool{
		"a":                     true,
		"0":                     true,
		"ab":                    true,
		"web-1":                 true,
		"my-app-2":              true,
		strings.Repeat("a", 63): true,
		"":                      false,
		"-":                     false,
		"-a":                    false,
		"a-":                    false,
		"my-app-":               false,
		"Web-1":                 false,
		"my.server":             false,
		"my_server":             false,
		"anna@laptop":           false,
		"a b":                   false,
		"../x":                  false,
		"a\n":                   false,
		strings.Repeat("a", 64): false,
	} {
		if got := ValidName(name); got != ok {
			t.Errorf("ValidName(%q) = %t, want %t", name, got, ok)
		}
		if err := CheckName(name); (err == nil) != ok {
			t.Errorf("CheckName(%q) = %v, want ok=%t", name, err, ok)
		}
	}
}

func TestValidBackupID(t *testing.T) {
	for id, ok := range map[string]bool{
		"20261031T140200Z-123456": true,
		"20261031T140200Z":        false,
		"20261031T140200Z-":       false,
		"20261031T140200Z-manual": false,
		"20261331T140200Z":        false,
		"20261031T140200Z/../x":   false,
		"../20261031T140200Z":     false,
		"20261031T140200Z" + "\n": false,
		"2026-10-31":              false,
		"":                        false,
	} {
		if got := ValidBackupID(id); got != ok {
			t.Errorf("ValidBackupID(%q) = %t, want %t", id, got, ok)
		}
	}
}

func TestValidDomain(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	max253 := label63 + "." + label63 + "." + label63 + "." + strings.Repeat("b", 57) + ".com"
	tooLong254 := label63 + "." + label63 + "." + label63 + "." + strings.Repeat("b", 58) + ".com"
	if len(max253) != 253 || len(tooLong254) != 254 {
		t.Fatalf("lengths = %d, %d", len(max253), len(tooLong254))
	}
	for domain, ok := range map[string]bool{
		"example.com":                    true,
		"sub.example.com":                true,
		"a-1.b-2.example.co.uk":          true,
		"0.1.ab":                         true,
		"xn--bcher-kva.example":          true,
		"sub.example.xn--p1ai":           true,
		"a.xn--vermgensberatung-pwb":     true,
		label63 + ".com":                 true,
		max253:                           true,
		"":                               false,
		"localhost":                      false,
		"127.0.0.1":                      false,
		"1.2.3.4":                        false,
		"::1":                            false,
		"2001:db8::1":                    false,
		"Example.com":                    false,
		"example.COM":                    false,
		"-example.com":                   false,
		"example-.com":                   false,
		".example.com":                   false,
		"example.com.":                   false,
		"a..b.com":                       false,
		"a.b":                            false,
		"a.123":                          false,
		"a.c0m":                          false,
		"a.xn--":                         false,
		"a.xn--x":                        false,
		"a.xn--ab-":                      false,
		"a_b.com":                        false,
		"example.com/path":               false,
		"example.com:80":                 false,
		"example.com\n":                  false,
		strings.Repeat("a", 64) + ".com": false,
		tooLong254:                       false,
	} {
		if got := ValidDomain(domain); got != ok {
			t.Errorf("ValidDomain(%q) = %t, want %t", domain, got, ok)
		}
	}
}
