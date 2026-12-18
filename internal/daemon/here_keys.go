package daemon

import (
	"cmp"
	"crypto/rsa"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/crypto/ssh"

	"github.com/axadrn/moin/internal/build"
)

var authorizedKeys = "/root/.ssh/authorized_keys"

type Key struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	line        string
}

func ValidKeyName(name string) bool { return serverName.MatchString(name) }

var errNotAKey = errors.New("that is not a public SSH key: pass the .pub file, like ~/.ssh/id_ed25519.pub")

func PlainKey(text string) (Key, error) {
	text = strings.TrimRight(strings.TrimLeft(text, " \t"), " \t\r\n")
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil {
		return Key{}, errNotAKey
	}
	_, certificate := pub.(*ssh.Certificate)
	if crypto, ok := pub.(ssh.CryptoPublicKey); ok {
		if rsaKey, ok := crypto.CryptoPublicKey().(*rsa.PublicKey); ok && rsaKey.N.BitLen() < 1024 {
			return Key{}, errNotAKey
		}
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	plain := text == line || strings.HasPrefix(text, line+" ")
	if certificate || pub.Type() == ssh.InsecureKeyAlgoDSA || !plain || strings.ContainsAny(text, "\r\n") {
		return Key{}, errNotAKey
	}
	return Key{Type: pub.Type(), Name: comment, Fingerprint: ssh.FingerprintSHA256(pub), line: line}, nil
}

func keyOf(line string) (Key, bool) {
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return Key{}, false
	}
	return Key{Type: pub.Type(), Name: comment, Fingerprint: ssh.FingerprintSHA256(pub), line: line}, true
}

func withName(key Key, name string) (string, bool) {
	line := strings.TrimRightFunc(key.line, unicode.IsSpace)
	if strings.ContainsAny(line, "\r\n") || !strings.HasSuffix(line, key.Name) {
		return "", false
	}
	line = strings.TrimRightFunc(strings.TrimSuffix(line, key.Name), unicode.IsSpace) + " " + name
	again, ok := keyOf(line)
	return line, ok && again.Fingerprint == key.Fingerprint && again.Name == name
}

func KeyIs(key Key, match string) bool {
	if strings.HasPrefix(match, "SHA256:") {
		return key.Fingerprint == match
	}
	return match != "" && key.Name == match
}

func lockKeys() (unlock func(), err error) {
	return fileLock(authorizedKeys + ".lock")
}

func KeysHere() ([]Key, error) {
	_, keys, err := readKeyLines()
	if err != nil {
		return nil, err
	}
	return append([]Key{}, keys...), nil
}

func AddKeyHere(text, name string) (Key, error) {
	if !ValidKeyName(name) {
		return Key{}, fmt.Errorf("%q cannot name a key: letters, digits, dots, dashes and underscores", name)
	}
	key, err := PlainKey(text)
	if err != nil {
		return Key{}, err
	}
	unlock, err := lockKeys()
	if err != nil {
		return Key{}, err
	}
	defer unlock()
	body, err := os.ReadFile(authorizedKeys)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Key{}, err
	}
	for each := range strings.Lines(string(body)) {
		old, ok := keyOf(each)
		switch {
		case ok && old.Fingerprint == key.Fingerprint:
			return Key{}, fmt.Errorf("the key %s is there already, as %s", key.Fingerprint, cmp.Or(old.Name, "unknown"))
		case ok && old.Name == name:
			return Key{}, fmt.Errorf("the name %s is taken by the key %s: pick another with --name", name, old.Fingerprint)
		}
	}
	kept := string(body)
	if kept != "" && !strings.HasSuffix(kept, "\n") {
		kept += "\n"
	}
	key.Name = name
	return key, writeWhole(authorizedKeys, []byte(kept+key.line+" "+name+"\n"))
}

func RenameKeyHere(match, name string) (Key, error) {
	if !ValidKeyName(name) {
		return Key{}, fmt.Errorf("%q cannot name a key: letters, digits, dots, dashes and underscores", name)
	}
	unlock, err := lockKeys()
	if err != nil {
		return Key{}, err
	}
	defer unlock()
	lines, keys, err := readKeyLines()
	if err != nil {
		return Key{}, err
	}
	key, err := FindKey(keys, match, "<server>", "rename <fingerprint> <new-name>")
	if err != nil {
		return Key{}, err
	}
	if i := slices.IndexFunc(keys, func(other Key) bool { return other.Name == name && other.Fingerprint != key.Fingerprint }); i >= 0 {
		return Key{}, fmt.Errorf("the name %s is taken by the key %s: pick another", name, keys[i].Fingerprint)
	}
	var kept strings.Builder
	for _, each := range lines {
		old, ok := keyOf(each)
		if !ok || old.Fingerprint != key.Fingerprint {
			kept.WriteString(each)
			continue
		}
		line, ok := withName(old, name)
		if !ok {
			return Key{}, fmt.Errorf("%s cannot rename the line of %s in %s. Change its comment there by hand", build.Name, key.Fingerprint, authorizedKeys)
		}
		kept.WriteString(line + "\n")
	}
	key.Name = name
	return key, writeWhole(authorizedKeys, []byte(kept.String()))
}

func readKeyLines() (lines []string, keys []Key, err error) {
	body, err := os.ReadFile(authorizedKeys)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	lines = slices.Collect(strings.Lines(string(body)))
	for _, each := range lines {
		if key, ok := keyOf(each); ok {
			keys = append(keys, key)
		}
	}
	return lines, keys, nil
}

func FindKey(keys []Key, match, server, how string) (Key, error) {
	var found []Key
	for _, key := range keys {
		same := func(other Key) bool { return other.Fingerprint == key.Fingerprint }
		if KeyIs(key, match) && !slices.ContainsFunc(found, same) {
			found = append(found, key)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return Key{}, fmt.Errorf("%s has no key %q: see them with `%s keys --server %s`", server, match, build.Name, server)
	}
	var each []string
	for _, key := range found {
		each = append(each, key.Type+" "+key.Fingerprint)
	}
	return Key{}, fmt.Errorf("%d keys are called %s: %s. Pick the one you mean by its fingerprint: `%s keys %s --server %s`", len(found), match, strings.Join(each, ", "), build.Name, how, server)
}

func RemoveKeyHere(match string) (Key, error) {
	unlock, err := lockKeys()
	if err != nil {
		return Key{}, err
	}
	defer unlock()
	lines, keys, err := readKeyLines()
	if err != nil {
		return Key{}, err
	}
	key, err := FindKey(keys, match, "<server>", "rm <fingerprint>")
	if err != nil {
		return Key{}, err
	}
	var kept strings.Builder
	left := false
	for _, each := range lines {
		other, ok := keyOf(each)
		if ok && other.Fingerprint == key.Fingerprint {
			continue
		}
		if _, err := PlainKey(each); err == nil {
			left = true
		}
		kept.WriteString(each)
	}
	if !left {
		return Key{}, fmt.Errorf("%s is root's last plain key: without it nobody may be able to log in. Add another first: `%s keys add <file.pub> --name <person> --server <server>`", cmp.Or(key.Name, key.Fingerprint), build.Name)
	}
	return key, writeWhole(authorizedKeys, []byte(kept.String()))
}
