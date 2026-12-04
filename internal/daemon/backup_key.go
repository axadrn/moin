package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"

	"github.com/axadrn/moin/protocol"
)

// Every copy is encrypted on the server before it leaves, with age and
// post-quantum keys (ML-KEM-768 with X25519), for two keys:
//
//   - The server's own key, made here. Its private half is in
//     /etc/moin/backup.key, for root only: the daily check and a restore
//     open the copies with it.
//   - Your key, made by the CLI on your laptop and shown once. The server
//     only ever gets its public half, in the config (backup_key): it can
//     write copies for you and never read one with it.
//
// When the server is gone its key is gone with it, and yours opens the
// copies: `moin backups restore … --key-file <file>`.
//
// Keys of the old kind, X25519 alone, still open the copies made with
// them: backup.key keeps the server's old key on its first line, and a
// restore takes your old key too. age never mixes the two kinds in one
// copy, so a copy is not encrypted for your key while it is of the old
// kind, and `moin` says so (backupKeyNeeds).

// serverKeyFile is where the private half of the server's key lives, next
// to the config.
func serverKeyFile() string {
	return filepath.Join(filepath.Dir(ConfigFile()), "backup.key")
}

// serverKeys reads the server's keys: the post-quantum one, and the one
// of the old kind, when it has one from before.
func serverKeys() ([]age.Identity, error) {
	file, err := os.Open(serverKeyFile())
	if err != nil {
		return nil, err
	}
	defer file.Close()
	keys, err := age.ParseIdentities(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", serverKeyFile(), err)
	}
	return keys, nil
}

// serverKey is the server's post-quantum key, nil when it has none yet.
func serverKey() (*age.HybridIdentity, error) {
	keys, err := serverKeys()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	for _, key := range keys {
		if key, ok := key.(*age.HybridIdentity); ok {
			return key, nil
		}
	}
	return nil, err
}

// makeServerKey reads the server's post-quantum key, and makes it when
// there is none yet: before the first copy, or next to the key of the old
// kind, which stays for the copies made with it. One command at a time
// makes it, so two at once end with the same key.
func makeServerKey() (*age.HybridIdentity, error) {
	if key, err := serverKey(); key != nil || err != nil {
		return key, err
	}
	unlock, err := fileLock(serverKeyFile() + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if key, err := serverKey(); key != nil || err != nil {
		return key, err
	}
	old, err := os.ReadFile(serverKeyFile())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(string(old)) + "\n" + key.String() + "\n"
	return key, writeWhole(serverKeyFile(), []byte(strings.TrimLeft(body, "\n")))
}

// encrypt wraps w: what goes in comes out encrypted for the server's key
// and for yours. Closing it ends the copy; it does not close w.
func (b *backups) encrypt(w io.Writer) (io.WriteCloser, error) {
	server, err := makeServerKey()
	if err != nil {
		return nil, fmt.Errorf("the server's backup key: %w", err)
	}
	keys := []age.Recipient{server.Recipient()}
	if yours := b.config().BackupKey; yours != nil && !yours.Old() {
		key, err := age.ParseHybridRecipient(yours.Public)
		if err != nil {
			return nil, fmt.Errorf("your backup key in the config: %w", err)
		}
		keys = append(keys, key)
	}
	return age.Encrypt(w, keys...)
}

// PrivateKey is the private half of a backup key of yours, of either
// kind: it opens copies, and String writes it as you keep it.
type PrivateKey interface {
	age.Identity
	String() string
}

// ParseBackupKey reads your backup key: a post-quantum one, or one of the
// old kind, which opens the copies made with it.
func ParseBackupKey(text string) (PrivateKey, error) {
	text = strings.TrimSpace(text)
	if key, err := age.ParseHybridIdentity(text); err == nil {
		return key, nil
	}
	if key, err := age.ParseX25519Identity(text); err == nil {
		return key, nil
	}
	return nil, errors.New("this is not a backup key: one starts with AGE-SECRET-KEY-PQ-1, or AGE-SECRET-KEY-1 for one of the old kind")
}

// errWrongKey is a copy that was encrypted for other keys.
var errWrongKey = errors.New("the key does not open this copy")

// decrypt opens a copy as it lies in the bucket: with the server's key, or
// with the key a restore brought. A plain copy, from before every copy was
// encrypted, is read as it is.
func (b *backups) decrypt(copy protocol.Copy, body io.Reader) (io.Reader, error) {
	if copy.Plain {
		return body, nil
	}
	if b.key != nil {
		return DecryptCopy(body, b.key)
	}
	keys, err := serverKeys()
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("this server has no backup key, so %w", errWrongKey)
	}
	if err != nil {
		return nil, fmt.Errorf("the server's backup key: %w", err)
	}
	return DecryptCopy(body, keys...)
}

// DecryptCopy opens an encrypted copy with one of keys. The CLI opens one
// on your laptop with yours, to prove your key.
func DecryptCopy(body io.Reader, keys ...age.Identity) (io.Reader, error) {
	plain, err := age.Decrypt(body, keys...)
	var wrong *age.NoIdentityMatchError
	if errors.As(err, &wrong) {
		return nil, errWrongKey
	}
	if err != nil {
		return nil, fmt.Errorf("the copy is not encrypted as it should be: %w", err)
	}
	return plain, nil
}
