package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/internal/build"
)

func UpgradeHere(ctx context.Context, dir string, out io.Writer) error {
	a := newApps(dir)
	var failed []error
	if err := moveCloudConfig(out); err != nil {
		failed = append(failed, fmt.Errorf("move the cloud config in %s: %w", ConfigFile(), err))
	}
	if err := moveProblems(dir); err != nil {
		failed = append(failed, fmt.Errorf("move the open problems: %w", err))
	}
	var moved []string
	for _, app := range a.names() {
		if err := a.moveDeploys(app, out); err != nil {
			failed = append(failed, fmt.Errorf("move the deploys of %s: %w", app, err))
			continue
		}
		moved = append(moved, app)
	}
	if err := renameBackupData(dir, a, out); err != nil {
		failed = append(failed, err)
	}
	if err := moveBucketBackups(ctx, out); err != nil {
		failed = append(failed, fmt.Errorf("move the backups in the bucket: %w", err))
	}
	for _, app := range moved {
		if err := a.startFromDeploys(ctx, app, out); err != nil {
			failed = append(failed, fmt.Errorf("%s still mounts files from its old folder: %w. Start it again: `%s`", app, err, appCommand(app, "app", "restart")))
		}
	}
	return errors.Join(failed...)
}

func (a *apps) oldDeploysDir(app string) string {
	return filepath.Join(a.appDir(app), "releases")
}

func (a *apps) moveDeploys(app string, out io.Writer) error {
	defer a.lockSaying(app, out)()
	old := a.oldDeploysDir(app)
	if !exists(old) {
		return nil
	}
	if exists(a.deploysDir(app)) {
		config, _ := readConfig()
		return fmt.Errorf("both %s and %s are there, because a deploy ran before the move. Move the folders of %s you want to keep into %s, remove %s, then run `%s` again", old, a.deploysDir(app), old, a.deploysDir(app), old, serverCommand(config.Name, "server", "update"))
	}
	entries, err := os.ReadDir(old)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := a.pointAtDeploys(app, filepath.Join(old, entry.Name())); err != nil {
			return err
		}
	}
	return os.Rename(old, a.deploysDir(app))
}

func (a *apps) pointAtDeploys(app, dir string) error {
	err := os.Rename(filepath.Join(dir, "release.json"), filepath.Join(dir, "deploy.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, name := range []string{"base.json", "compose.json"} {
		if err := replaceInFile(filepath.Join(dir, name), a.oldDeploysDir(app)+"/", a.deploysDir(app)+"/"); err != nil {
			return err
		}
	}
	return nil
}

func (a *apps) startFromDeploys(ctx context.Context, app string, out io.Writer) error {
	defer a.lockSaying(app, out)()
	if a.current(app) == 0 || a.stoppedOnPurpose(app) {
		return nil
	}
	ids, err := a.output(ctx, "docker", "ps", "-a", "-q", "--filter", "label=com.docker.compose.project="+app)
	if err != nil || strings.TrimSpace(ids) == "" {
		return err
	}
	sources, err := a.output(ctx, "docker", append([]string{"inspect", "-f", `{{range .Mounts}}{{.Source}}{{"\n"}}{{end}}`}, strings.Fields(ids)...)...)
	if err != nil {
		return err
	}
	if !mountsFrom(sources, a.oldDeploysDir(app)) {
		return nil
	}
	fmt.Fprintf(out, "Starting %s again from its new folder\n", app)
	return a.upApp(ctx, app, a.composeJSON(app), a.live(app), func(string, ...any) {}, "up", "-d", "--remove-orphans")
}

func mountsFrom(sources, folder string) bool {
	for _, source := range strings.Split(sources, "\n") {
		if strings.HasPrefix(strings.TrimSpace(source), folder+"/") {
			return true
		}
	}
	return false
}

func (a *apps) lockSaying(app string, out io.Writer) func() {
	if unlock, ok := tryFileLock(a.lockFile(app)); ok {
		unlock()
	} else {
		fmt.Fprintf(out, "Waiting for %s…\n", app)
	}
	return a.lock(app)
}

func replaceInFile(path, from, to string) error {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !bytes.Contains(body, []byte(from)) {
		return nil
	}
	return writeWhole(path, bytes.ReplaceAll(body, []byte(from), []byte(to)))
}

func moveCloudConfig(out io.Writer) error {
	file := ConfigFile()
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	unlock, err := fileLock(configLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	body, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	root := doc.Content[0]
	watchersAt, formerAt, hasCloud := -1, -1, false
	for i := 0; i+1 < len(root.Content); i += 2 {
		switch root.Content[i].Value {
		case "watchers":
			watchersAt = i
		case "former_names":
			formerAt = i
		case "cloud":
			hasCloud = true
		}
	}
	if watchersAt < 0 && formerAt < 0 {
		return nil
	}
	var dropped []string
	if watchersAt >= 0 {
		var kept *yaml.Node
		kept, dropped = splitCloudEntries(root.Content[watchersAt+1], !hasCloud)
		if kept != nil {
			root.Content[watchersAt].Value = "cloud"
			root.Content[watchersAt+1] = kept
		} else {
			root.Content = slices.Delete(root.Content, watchersAt, watchersAt+2)
		}
	}
	if formerAt >= 0 {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "former_names" {
				root.Content = slices.Delete(root.Content, i, i+2)
				break
			}
		}
	}
	updated, err := yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	if err := writeWhole(file, updated); err != nil {
		return err
	}
	for _, url := range dropped {
		fmt.Fprintf(out, "Removed watcher %s from %s: %s only reports to %s cloud now\n", url, file, build.Name, build.Name)
	}
	return nil
}

func splitCloudEntries(list *yaml.Node, keepOne bool) (kept *yaml.Node, dropped []string) {
	if list.Kind != yaml.SequenceNode {
		return nil, nil
	}
	for _, item := range list.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		var entry Cloud
		if item.Decode(&entry) != nil {
			continue
		}
		if keepOne && kept == nil && strings.TrimRight(entry.URL, "/") == build.CloudURL() {
			kept = item
			continue
		}
		if entry.URL != "" {
			dropped = append(dropped, entry.URL)
		}
	}
	return kept, dropped
}

func moveProblems(dir string) error {
	return changeState(dir, func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'alerts'`).Scan(&found); err != nil {
			return err
		}
		if found != 0 {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO problems (key, event, server, app, title, text, ok) SELECT key, event, server, app, title, text, ok FROM alerts`); err != nil {
				return err
			}
			if _, err := tx.Exec(`DROP TABLE alerts`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE OR IGNORE problems SET key = 'cloud', event = 'cloud' WHERE key = 'watchers'`); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM problems WHERE key = 'watchers'`)
		return err
	})
}

func renameBackupData(dir string, a *apps, out io.Writer) error {
	var failed []error
	if err := renameBackupColumns(dir); err != nil {
		failed = append(failed, fmt.Errorf("rename backup columns in %s: %w", stateFile, err))
	}
	if err := renameBackupProblems(dir); err != nil {
		failed = append(failed, fmt.Errorf("rename backup problems in %s: %w", stateFile, err))
	}
	for _, app := range a.names() {
		if err := a.renameBackupKeys(app, out); err != nil {
			failed = append(failed, fmt.Errorf("rename backup keys of %s: %w", app, err))
		}
	}
	return errors.Join(failed...)
}

func renameBackupColumns(dir string) error {
	if !exists(filepath.Join(dir, stateFile)) {
		return nil
	}
	return changeState(dir, func(tx *sql.Tx) error {
		renames := []struct{ table, from, to string }{
			{"backups", "last_copy", "last_backup"},
			{"backups", "copy_error", "backup_error"},
			{"backups", "checked_copy", "checked_backup"},
			{"checks", "copy", "backup"},
		}
		for _, r := range renames {
			hasFrom, err := hasColumn(tx, r.table, r.from)
			if err != nil {
				return err
			}
			if !hasFrom {
				continue
			}
			hasTo, err := hasColumn(tx, r.table, r.to)
			if err != nil {
				return err
			}
			if hasTo {
				continue
			}
			if _, err := tx.Exec("ALTER TABLE " + r.table + " RENAME COLUMN " + r.from + " TO " + r.to); err != nil {
				return err
			}
		}
		return nil
	})
}

func renameBackupProblems(dir string) error {
	return changeState(dir, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO problems (key, event, server, app, title, text, ok) SELECT 'cloud-backup/' || substr(key, length('cloud-copy/') + 1), 'cloud-backup', server, app, title, text, ok FROM problems WHERE key GLOB 'cloud-copy/*'`); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM problems WHERE key GLOB 'cloud-copy/*'`)
		return err
	})
}

func hasColumn(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (a *apps) renameBackupKeys(app string, out io.Writer) error {
	defer a.lockSaying(app, out)()
	if err := renameNestedKey(a.appFile(app), "before_sql", "copy", "backup"); err != nil {
		return err
	}
	entries, err := os.ReadDir(a.deploysDir(app))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(a.deploysDir(app), entry.Name(), "deploy.json")
		if err := renameNestedKey(path, "deploy", "copies", "backups"); err != nil {
			return err
		}
	}
	return nil
}

func renameNestedKey(path, parent, from, to string) error {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	child, ok := doc[parent].(map[string]any)
	if !ok {
		return nil
	}
	val, ok := child[from]
	if !ok {
		return nil
	}
	if _, exists := child[to]; !exists {
		child[to] = val
	}
	delete(child, from)
	return writeState(path, doc)
}

func moveBucketBackups(ctx context.Context, out io.Writer) error {
	config, err := LoadConfig()
	if err != nil || config.Bucket == nil {
		return err
	}
	bucket := config.Bucket
	base := strings.Trim(path.Join(bucket.Path, config.Name), "/")
	if base == "" {
		return nil
	}
	prefix := base + "/"
	client := s3Client(bucket)
	name := aws.String(bucket.Bucket)
	var old []string
	existing := map[string]bool{}
	pages := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{Bucket: name, Prefix: aws.String(prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return bucketError{err}
		}
		for _, object := range page.Contents {
			key := aws.ToString(object.Key)
			if _, ok := movedBackupKey(prefix, key); ok {
				old = append(old, key)
			} else {
				existing[key] = true
			}
		}
	}
	slices.Sort(old)
	kept := 0
	var failed []error
	for _, key := range old {
		target, _ := movedBackupKey(prefix, key)
		if !existing[target] {
			_, err := client.CopyObject(ctx, &s3.CopyObjectInput{
				Bucket:     name,
				Key:        aws.String(target),
				CopySource: aws.String(copySource(bucket.Bucket, key)),
			})
			if err != nil {
				failed = append(failed, fmt.Errorf("copy %s: %w", key, bucketError{err}))
				continue
			}
			existing[target] = true
		}
		_, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: name, Key: aws.String(key)})
		if refused(err) {
			kept++
			continue
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("delete %s: %w", key, bucketError{err}))
		}
	}
	if kept > 0 {
		fmt.Fprintf(out, "%d old backups could not be deleted, locked or not allowed by the key. They are in backups/ too. Delete the copies/ folders under %s once you can\n", kept, prefix)
	}
	return errors.Join(failed...)
}

func movedBackupKey(prefix, key string) (string, bool) {
	rel, ok := strings.CutPrefix(key, prefix)
	if !ok {
		return "", false
	}
	parts := strings.Split(rel, "/")
	if len(parts) != 4 || parts[0] == "" || parts[1] == "" || parts[2] != "copies" || parts[3] == "" {
		return "", false
	}
	parts[2] = "backups"
	return prefix + strings.Join(parts, "/"), true
}

func copySource(bucket, key string) string {
	return strings.ReplaceAll((&url.URL{Path: bucket + "/" + key}).EscapedPath(), "+", "%2B")
}
