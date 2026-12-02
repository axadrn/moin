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
	_, keys, err := readKeyLines()
	if err != nil {
		return nil, err
	}
	return append([]Key{}, keys...), nil
}

// AddKeyHere adds one plain public key, the line of a .pub file, with
// name as its comment. Each name is on one key only. A key that is there
// already stops: `moin keys rename` gives it another name.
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
	// A new key gets a line at the end. Every other line stays as it is.
	kept := string(body)
	if kept != "" && !strings.HasSuffix(kept, "\n") {
		kept += "\n"
	}
	key.Name = name
	return key, writeWhole(authorizedKeys, []byte(kept+key.line+" "+name+"\n"))
}

// RenameKeyHere gives the key that match names, by its name or its
// fingerprint, a new name. Only the comment of its lines changes. Each
// name is on one key only.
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

// readKeyLines reads authorized_keys: every line as it is written, and
// the keys on them.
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

// FindKey is the one key that match names, by its name or its
// fingerprint. A key on two lines is one key. No key and two keys stop:
// two are listed, and how is the command that takes one by its
// fingerprint, like "rm <fingerprint>".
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

// RemoveKeyHere removes the key whose name or fingerprint is match, on
// every line it is on. Root keeps at least one plain key, as moin adds
// them: a line with options, a DSA key or a certificate may not let
// anyone in.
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
