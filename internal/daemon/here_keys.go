package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

// Who may run moin on a server is whoever can SSH to it as root: a team
// is the keys in root's authorized_keys. `moin keys` edits that file.
// A key's name is the comment at the end of its line.

// authorizedKeys is root's file of SSH keys.
var authorizedKeys = "/root/.ssh/authorized_keys"

// Key is one SSH key that may log in as root. Name is "" for a key
// without one.
type Key struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	// head is the line without the name: options, type and key.
	head string
}

// ValidKeyName reports whether name can name a key: the same rule as a
// server's name, letters, digits, dots, dashes and underscores.
func ValidKeyName(name string) bool { return serverName.MatchString(name) }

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
		if key, ok := ParseKey(line); ok {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// AddKeyHere adds one public key, a line of a .pub file, with name as
// its comment. Each name is on one key only. A key that is there already
// gets the new name: that is how a key from before gets one.
func AddKeyHere(line, name string) (Key, error) {
	if !ValidKeyName(name) {
		return Key{}, fmt.Errorf("%q cannot name a key: letters, digits, dots, dashes and underscores", name)
	}
	key, ok := ParseKey(line)
	if !ok {
		return Key{}, errors.New("that is not a public SSH key: pass the .pub file, like ~/.ssh/id_ed25519.pub")
	}
	body, err := os.ReadFile(authorizedKeys)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Key{}, err
	}
	// The key's line gets the name, with its options. A new key gets a
	// line at the end.
	var text strings.Builder
	found := false
	for each := range strings.Lines(string(body)) {
		old, ok := ParseKey(each)
		switch {
		case ok && old.Name == name && old.Fingerprint == key.Fingerprint:
			return Key{}, fmt.Errorf("the key %s is there already, as %s", key.Fingerprint, name)
		case ok && old.Name == name:
			return Key{}, fmt.Errorf("the name %s is taken by the key %s: pick another with --name", name, old.Fingerprint)
		case ok && old.Fingerprint == key.Fingerprint:
			text.WriteString(old.head + " " + name + "\n")
			found = true
		default:
			text.WriteString(each)
		}
	}
	key.Name = name
	if !found {
		if text.Len() > 0 && !strings.HasSuffix(text.String(), "\n") {
			text.WriteString("\n")
		}
		text.WriteString(key.head + " " + name + "\n")
	}
	return key, writeWhole(authorizedKeys, []byte(text.String()))
}

// RemoveKeyHere removes the key whose name or fingerprint is match. It
// refuses the key this SSH session logged in with, so you never lock
// yourself out. session is $SSH_CONNECTION of the session.
func RemoveKeyHere(ctx context.Context, match, session string) (Key, error) {
	keys, err := KeysHere()
	if err != nil {
		return Key{}, err
	}
	// A key on two lines is one key: both lines go.
	var matches []Key
	for _, key := range keys {
		same := func(other Key) bool { return other.Fingerprint == key.Fingerprint }
		if match != "" && (key.Fingerprint == match || key.Name == match) && !slices.ContainsFunc(matches, same) {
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
	own := sessionKey(ctx, session)
	if own == "" {
		return Key{}, errors.New("cannot tell which key this SSH session uses, so " + build.Name + " removes none. Remove the line from " + authorizedKeys + " by hand")
	}
	if own == key.Fingerprint {
		return Key{}, errors.New("this SSH session logged in with that key: remove it from another key's session")
	}
	body, err := os.ReadFile(authorizedKeys)
	if err != nil {
		return Key{}, err
	}
	var kept strings.Builder
	for line := range strings.Lines(string(body)) {
		if parsed, ok := ParseKey(line); ok && parsed.Fingerprint == key.Fingerprint {
			continue
		}
		kept.WriteString(line)
	}
	return key, writeWhole(authorizedKeys, []byte(kept.String()))
}

// ParseKey reads one line of authorized_keys or of a .pub file: options
// may come first, then the type, the key and a comment, the key's name.
// Blank lines and # comments are no key.
func ParseKey(line string) (Key, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") || strings.ContainsAny(line, "\r\n") {
		return Key{}, false
	}
	fields := strings.Fields(line)
	// end is where the field read last ends in line, so the head keeps
	// the options as they are written.
	end := 0
	for i := 0; i+1 < len(fields); i++ {
		end += strings.Index(line[end:], fields[i]) + len(fields[i])
		if !isKeyType(fields[i]) {
			continue
		}
		blob, err := base64.StdEncoding.DecodeString(fields[i+1])
		if err != nil {
			return Key{}, false
		}
		sum := sha256.Sum256(blob)
		return Key{
			Type:        fields[i],
			Name:        strings.Join(fields[i+2:], " "),
			Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]),
			head:        line[:end+strings.Index(line[end:], fields[i+1])+len(fields[i+1])],
		}, true
	}
	return Key{}, false
}

// isKeyType reports whether word is an SSH key type, like ssh-ed25519.
func isKeyType(word string) bool {
	return strings.HasPrefix(word, "ssh-") || strings.HasPrefix(word, "ecdsa-sha2-") || strings.HasPrefix(word, "sk-")
}

// sessionKey is the fingerprint of the key the SSH session logged in with,
// from sshd's line in the journal, like "Accepted publickey for root from
// 203.0.113.7 port 51234 ssh2: ED25519 SHA256:…". "" when it is not there.
func sessionKey(ctx context.Context, session string) string {
	fields := strings.Fields(session)
	if len(fields) < 2 {
		return ""
	}
	from := " from " + fields[0] + " port " + fields[1] + " "
	output, err := exec.CommandContext(ctx, "journalctl", "--no-pager", "-o", "cat", "-n", "5000", "-t", "sshd", "-t", "sshd-session").Output()
	if err != nil {
		return ""
	}
	own := ""
	for line := range strings.Lines(string(output)) {
		if strings.HasPrefix(line, "Accepted publickey ") && strings.Contains(line, from) {
			words := strings.Fields(line)
			own = words[len(words)-1]
		}
	}
	return own
}
