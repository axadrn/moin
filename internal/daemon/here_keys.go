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

// Who may run moin on a server is whoever can SSH to it as root: a team
// is the keys in root's authorized_keys. `moin keys` edits that file.
// A key's name is the comment at the end of its line.
//
// The file decides who is root, so moin reads it with ssh's own parser,
// changes only what it must, and keeps every other line byte for byte.

// authorizedKeys is root's file of SSH keys.
var authorizedKeys = "/root/.ssh/authorized_keys"

// Key is one SSH key that may log in as root. Name is "" for a key
// without one.
type Key struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	// line is the key's line in authorized_keys, or a new key's line
	// without a name.
	line string
}

// ValidKeyName reports whether name can name a key: the same rule as a
// server's name, letters, digits, dots, dashes and underscores.
func ValidKeyName(name string) bool { return serverName.MatchString(name) }

// errNotAKey is the answer to anything but one plain public key.
var errNotAKey = errors.New("that is not a public SSH key: pass the .pub file, like ~/.ssh/id_ed25519.pub")

// PlainKey reads a .pub file: one line with the type, a space, the key
// and maybe a comment. Options, anything before the type, a type ssh does
// not know, a certificate, a DSA key, an RSA key sshd refuses or a second
// line stop: a key moin adds logs in as root, with no conditions and
// nothing else on its line.
func PlainKey(text string) (Key, error) {
	// sshd skips only spaces and tabs before a key.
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
	// The line moin writes is ssh's own: the type and the key. The file
	// must start with exactly that.
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	plain := text == line || strings.HasPrefix(text, line+" ")
	if certificate || pub.Type() == ssh.InsecureKeyAlgoDSA || !plain || strings.ContainsAny(text, "\r\n") {
		return Key{}, errNotAKey
	}
	return Key{Type: pub.Type(), Name: comment, Fingerprint: ssh.FingerprintSHA256(pub), line: line}, nil
}

// keyOf reads one line of authorized_keys with ssh's parser: options
// may come first, then the type, the key and a comment, the key's name.
// A line it cannot read, like a # comment, is no key.
func keyOf(line string) (Key, bool) {
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return Key{}, false
	}
	return Key{Type: pub.Type(), Name: comment, Fingerprint: ssh.FingerprintSHA256(pub), line: line}, true
}

// withName is the key's line with name as its comment. The options, the
// type and the key stay as they are written. ok is false when the new
// line would not read back as the same key with that name: then nothing
// changes.
func withName(key Key, name string) (string, bool) {
	line := strings.TrimRightFunc(key.line, unicode.IsSpace)
	if strings.ContainsAny(line, "\r\n") || !strings.HasSuffix(line, key.Name) {
		return "", false
	}
	line = strings.TrimRightFunc(strings.TrimSuffix(line, key.Name), unicode.IsSpace) + " " + name
	again, ok := keyOf(line)
	return line, ok && again.Fingerprint == key.Fingerprint && again.Name == name
}

// KeyIs reports whether match names key: its fingerprint, or its name.
// A fingerprint is never read as a name, and "" names no key.
func KeyIs(key Key, match string) bool {
	if strings.HasPrefix(match, "SHA256:") {
		return key.Fingerprint == match
	}
	return match != "" && key.Name == match
}

// lockKeys holds the lock of authorized_keys while moin changes it, so
// two commands at once never undo each other.
func lockKeys() (unlock func(), err error) {
	return fileLock(authorizedKeys + ".lock")
}

// KeysHere lists the keys in root's authorized_keys.
func KeysHere() ([]Key, error) {
	body, err := os.ReadFile(authorizedKeys)
	if errors.Is(err, os.ErrNotExist) {
		return []Key{}, nil
	}
	if err != nil {
		return nil, err
	}
	keys := []Key{}
	for line := range strings.Lines(string(body)) {
		if key, ok := keyOf(line); ok {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// AddKeyHere adds one plain public key, the line of a .pub file, with
// name as its comment. Each name is on one key only. A key that is there
// already gets the new name: that is how a key from before gets one.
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
	// The key's line gets the name. A new key gets a line at the end.
	// Every other line stays as it is.
	var kept strings.Builder
	found := false
	for each := range strings.Lines(string(body)) {
		old, ok := keyOf(each)
		switch {
		case ok && old.Name == name && old.Fingerprint == key.Fingerprint:
			return Key{}, fmt.Errorf("the key %s is there already, as %s", key.Fingerprint, name)
		case ok && old.Name == name:
			return Key{}, fmt.Errorf("the name %s is taken by the key %s: pick another with --name", name, old.Fingerprint)
		case ok && old.Fingerprint == key.Fingerprint:
			line, ok := withName(old, name)
			if !ok {
				return Key{}, fmt.Errorf("%s cannot rename the line of %s in %s. Change its comment there by hand", build.Name, key.Fingerprint, authorizedKeys)
			}
			kept.WriteString(line + "\n")
			found = true
		default:
			kept.WriteString(each)
		}
	}
	if !found {
		if kept.Len() > 0 && !strings.HasSuffix(kept.String(), "\n") {
			kept.WriteString("\n")
		}
		kept.WriteString(key.line + " " + name + "\n")
	}
	key.Name = name
	return key, writeWhole(authorizedKeys, []byte(kept.String()))
}

// RemoveKeyHere removes the key whose name or fingerprint is match, on
// every line it is on. Root keeps at least one plain key, as moin adds
// them: a line with options, a DSA key or a certificate may not let
// anyone in. The CLI never sends a key of its own laptop.
func RemoveKeyHere(match string) (Key, error) {
	unlock, err := lockKeys()
	if err != nil {
		return Key{}, err
	}
	defer unlock()
	body, err := os.ReadFile(authorizedKeys)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Key{}, err
	}
	lines := slices.Collect(strings.Lines(string(body)))
	// A key on two lines is one key.
	var matches []Key
	for _, each := range lines {
		key, ok := keyOf(each)
		same := func(other Key) bool { return other.Fingerprint == key.Fingerprint }
		if ok && KeyIs(key, match) && !slices.ContainsFunc(matches, same) {
			matches = append(matches, key)
		}
	}
	if len(matches) == 0 {
		return Key{}, fmt.Errorf("no key %q: see them with `%s keys --server <server>`", match, build.Name)
	}
	if len(matches) > 1 {
		var each []string
		for _, key := range matches {
			each = append(each, key.Type+" "+key.Fingerprint)
		}
		return Key{}, fmt.Errorf("%d keys are called %s: %s. Take out the one you mean by its fingerprint: `%s keys rm <fingerprint> --server <server>`", len(matches), match, strings.Join(each, ", "), build.Name)
	}
	key := matches[0]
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
