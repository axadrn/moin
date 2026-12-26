package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

func serverKeyFile() string {
	return filepath.Join(filepath.Dir(ConfigFile()), "backup.key")
}

func serverKey() (*age.HybridIdentity, error) {
	body, err := os.ReadFile(serverKeyFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := age.ParseHybridIdentity(strings.TrimSpace(string(body)))
	if err != nil {
		return nil, fmt.Errorf("%s holds no backup key", serverKeyFile())
	}
	return key, nil
}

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
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, err
	}
	return key, writeWhole(serverKeyFile(), []byte(key.String()+"\n"))
}

func (b *backups) encrypt(w io.Writer) (io.WriteCloser, error) {
	server, err := makeServerKey()
	if err != nil {
		return nil, fmt.Errorf("the server's backup key: %w", err)
	}
	keys := []age.Recipient{server.Recipient()}
	if yours := b.config().BackupKey; yours != nil {
		key, err := age.ParseHybridRecipient(yours.Public)
		if err != nil {
			return nil, fmt.Errorf("your backup key in the config: %w", err)
		}
		keys = append(keys, key)
	}
	return age.Encrypt(w, keys...)
}

var errWrongKey = errors.New("this key does not open the backup")

var errNoServerKey = errors.New("this server has no backup key")

func (b *backups) decrypt(body io.Reader) (io.Reader, error) {
	key := b.key
	if key == nil {
		server, err := serverKey()
		if err != nil {
			return nil, fmt.Errorf("the server's backup key: %w", err)
		}
		if server == nil {
			return nil, errNoServerKey
		}
		key = server
	}
	return DecryptBackup(body, key)
}

func parseBackupKey(raw string) (age.Identity, error) {
	key, err := age.ParseHybridIdentity(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("this is not a backup key: one starts with AGE-SECRET-KEY-PQ-1")
	}
	return key, nil
}

func DecryptBackup(body io.Reader, key age.Identity) (io.Reader, error) {
	plain, err := age.Decrypt(body, key)
	var wrong *age.NoIdentityMatchError
	if errors.As(err, &wrong) {
		return nil, errWrongKey
	}
	if err != nil {
		return nil, fmt.Errorf("the backup is not encrypted as it should be: %w", err)
	}
	return plain, nil
}
