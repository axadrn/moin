package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

type postgresEngine struct {
	b        *backups
	app      string
	database protocol.Database
}

func (e *postgresEngine) target(ctx context.Context) (pgTarget, error) {
	t, err := e.b.apps.postgres(ctx, e.app, e.database)
	if e.database.Name != "" {
		t.database = e.database.Name
	}
	return t, err
}

var maintenanceDatabases = []string{"postgres", "template0", "template1"}

func extraDatabase(name, main string) bool {
	return name != "" && name != main && !strings.HasPrefix(name, ourName+"_") && !slices.Contains(maintenanceDatabases, name)
}

func (b *backups) databases(ctx context.Context, app string) []protocol.Database {
	var all []protocol.Database
	for _, database := range b.apps.live(app).Databases {
		all = append(all, database)
		if database.Postgres() {
			all = append(all, b.extraPostgresDatabases(ctx, app, database)...)
		}
	}
	if b.config().Backups.Apps[app].Files && b.apps.current(app) > 0 {
		if targets, err := b.apps.appFileTargets(ctx, app); err != nil || len(targets) > 0 {
			all = append(all, filesDatabase())
		}
	}
	return all
}

func (b *backups) extraPostgresDatabases(ctx context.Context, app string, database protocol.Database) []protocol.Database {
	t, err := b.apps.postgres(ctx, app, database)
	if err != nil {
		return nil
	}
	out, err := admin(ctx, t, `SELECT datname FROM pg_database WHERE NOT datistemplate ORDER BY datname;`, nil)
	if err != nil {
		return nil
	}
	var extra []protocol.Database
	for _, name := range strings.Split(out, "\n") {
		if extraDatabase(name, t.database) {
			extra = append(extra, protocol.Database{Path: database.Path + "/" + name, Kind: database.Kind, Service: database.Service, Name: name})
		}
	}
	return extra
}

func (e *postgresEngine) Backup(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	return t.exec(ctx, nil, w, "pg_dump", "-Fc", "-h", pgSocket, "-U", t.user, "-d", t.database)
}

func admin(ctx context.Context, t pgTarget, sql string, vars map[string]string) (string, error) {
	t.database = "template1"
	out, err := t.psql(ctx, sql, vars, false)
	return strings.TrimSpace(out), err
}

func load(ctx context.Context, t pgTarget, name string, backup io.Reader) error {
	_, err := admin(ctx, t, `DROP DATABASE IF EXISTS :"db"; CREATE DATABASE :"db" TEMPLATE template0;`, map[string]string{"db": name})
	if err != nil {
		return err
	}
	if err := t.exec(ctx, backup, io.Discard, "pg_restore", "--exit-on-error", "-h", pgSocket, "-U", t.user, "-d", name); err != nil {
		_, _ = admin(context.WithoutCancel(ctx), t, `DROP DATABASE IF EXISTS :"db";`, map[string]string{"db": name})
		return err
	}
	return nil
}

func dbExists(ctx context.Context, t pgTarget, name string) (bool, error) {
	out, err := admin(ctx, t, `SELECT count(*) FROM pg_database WHERE datname = :'db';`, map[string]string{"db": name})
	return out == "1", err
}

func swap(ctx context.Context, t pgTarget, live, aside, built string) error {
	var err error
	for try := 0; try < 10; try++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_, err = admin(ctx, t, `SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname IN (:'live', :'built') AND pid <> pg_backend_pid();
BEGIN;
ALTER DATABASE :"live" RENAME TO :"aside";
ALTER DATABASE :"built" RENAME TO :"live";
COMMIT;`, map[string]string{"live": live, "aside": aside, "built": built})
		if err == nil || !strings.Contains(err.Error(), "being accessed") {
			return err
		}
	}
	return err
}

func moinName(what, database string) string {
	sum := sha256.Sum256([]byte(database))
	return ourName + "_" + what + "_" + hex.EncodeToString(sum[:4])
}

func undoName(database, id string) string {
	return strings.Replace(moinName("before", database), "_before_", "_before_"+strings.ToLower(id)+"_", 1)
}

func (e *postgresEngine) Size(ctx context.Context) (int64, error) {
	t, err := e.target(ctx)
	if err != nil {
		return 0, err
	}
	out, err := admin(ctx, t, `SELECT pg_database_size(:'db');`, map[string]string{"db": t.database})
	if err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	var size int64
	if _, err := fmt.Sscan(out, &size); err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	return size, nil
}

func pgRoom(ctx context.Context, t pgTarget, need int64) error {
	dir, err := admin(ctx, t, `SELECT current_setting('data_directory');`, nil)
	if err != nil {
		return fmt.Errorf("see how much room the Postgres has: %w", err)
	}
	var df bytes.Buffer
	if err := t.exec(ctx, nil, &df, "df", "-Pk", dir); err != nil {
		return fmt.Errorf("see how much room the Postgres has: %w", err)
	}
	fields := strings.Fields(df.String())
	if len(fields) < 10 {
		return errors.New("see how much room the Postgres has: df said nothing")
	}
	var freeKB int64
	fmt.Sscan(fields[len(fields)-3], &freeKB)
	free := freeKB * 1024
	if free < need+spareRoom {
		return fmt.Errorf("the volume of the Postgres has %s free and this needs %s: free some space", human.Size(float64(free)), human.Size(float64(need+spareRoom)))
	}
	return nil
}

func (e *postgresEngine) Restore(ctx context.Context, from source, keepAs string) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	live := t.database
	aside := undoName(live, keepAs)
	var incoming string
	if from.undo != "" {
		incoming = undoName(live, from.undo)
		found, err := dbExists(ctx, t, incoming)
		if err != nil {
			return fmt.Errorf("look for the state before the restore: %w; nothing changed", err)
		}
		if !found {
			return fmt.Errorf("there is no state before the restore %s: it is older than the app keeps", from.undo)
		}
	} else {
		incoming = moinName("restore", live)
		defer func() {
			_, _ = admin(context.WithoutCancel(ctx), t, `DROP DATABASE IF EXISTS :"db";`, map[string]string{"db": incoming})
		}()
		if err := e.build(ctx, t, from, incoming); err != nil {
			return fmt.Errorf("%w; nothing changed", err)
		}
	}
	others, err := e.b.otherServices(e.app, e.database.Service)
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	start := func() error { return nil }
	if len(others) > 0 {
		start, err = e.b.apps.stopServices(ctx, e.app, others...)
		if err != nil {
			return err
		}
	}
	ctx = context.WithoutCancel(ctx)
	if err := e.switchIn(ctx, t, live, aside, incoming); err != nil {
		return errors.Join(err, start())
	}
	if err := start(); err != nil {
		return fmt.Errorf("the restored data is in place, but %w", err)
	}
	return nil
}

func (e *postgresEngine) build(ctx context.Context, t pgTarget, from source, name string) error {
	if err := pgRoom(ctx, t, from.size); err != nil {
		return err
	}
	if err := load(ctx, t, name, from.backup); err != nil {
		return err
	}
	_, err := admin(ctx, t, `SELECT pg_get_userbyid(datdba) AS owner FROM pg_database WHERE datname = :'live' \gset
ALTER DATABASE :"built" OWNER TO :"owner";`, map[string]string{"live": t.database, "built": name})
	if err != nil {
		return fmt.Errorf("give the restored database its owner: %w", err)
	}
	return nil
}

func (e *postgresEngine) switchIn(ctx context.Context, t pgTarget, live, aside, incoming string) error {
	err := swap(ctx, t, live, aside, incoming)
	if err == nil {
		return nil
	}
	switched, lookErr := dbExists(ctx, t, aside)
	if lookErr != nil {
		return fmt.Errorf("%s cannot tell whether the restore switched (%w): look at the app's data", build.Name, err)
	}
	if switched {
		return nil
	}
	return fmt.Errorf("switch: %w; nothing changed", err)
}

func (e *postgresEngine) Recover(ctx context.Context, mark restoreMark) (bool, error) {
	t, err := e.target(ctx)
	if err == nil {
		err = waitFor(ctx, t.container, func(ctx context.Context) bool {
			_, err := admin(ctx, t, `SELECT 1;`, nil)
			return err == nil
		})
	}
	if err != nil {
		return false, err
	}
	switched, err := dbExists(ctx, t, undoName(t.database, mark.Undo))
	if err != nil {
		return false, err
	}
	if !switched && mark.From == "" {
		_, err = admin(ctx, t, `DROP DATABASE IF EXISTS :"db";`, map[string]string{"db": moinName("restore", t.database)})
	}
	return switched, err
}

func (e *postgresEngine) Check(ctx context.Context, from source) error {
	t, err := e.target(ctx)
	if err == nil {
		err = e.b.apps.roomForCheck(ctx, from.size)
	}
	var roles bytes.Buffer
	if err == nil {
		err = t.exec(ctx, nil, &roles, "pg_dumpall", "--roles-only", "--no-role-passwords", "-h", pgSocket, "-U", t.user)
	}
	if err != nil {
		return notChecked{err}
	}
	name, remove := e.b.apps.throwawayContainer(ctx, "check", e.app, e.database.Service)
	defer remove()
	check := pgTarget{container: name, user: t.user, database: ourName + "_check"}
	if err := e.b.apps.mirror(ctx, t.container, name, []string{"POSTGRES_PASSWORD=" + rand.Text(), "POSTGRES_USER=" + t.user}, check.answers); err != nil {
		return notChecked{fmt.Errorf("start a Postgres for the check: %w", err)}
	}
	err = check.exec(ctx, &roles, io.Discard, "psql", "-X", "-q", "-h", pgSocket, "-U", check.user, "-d", "template1")
	if err != nil {
		return notChecked{fmt.Errorf("make the roles for the check: %w", err)}
	}
	if err := load(ctx, check, check.database, from.backup); err != nil {
		return err
	}
	_, err = check.psql(ctx, `DO $$ DECLARE t record; BEGIN
FOR t IN SELECT schemaname, tablename FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema') LOOP
	EXECUTE format('SELECT sum(length(x::text)) FROM %I.%I x', t.schemaname, t.tablename);
END LOOP; END $$;`, nil, false)
	return err
}

func (e *postgresEngine) Undos(ctx context.Context) ([]protocol.Backup, error) {
	t, err := e.target(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ourName + "_before_"
	hash := strings.TrimPrefix(moinName("before", t.database), prefix)
	pattern := strings.ReplaceAll(ourName, "_", `\_`) + `\_before\_%\_` + hash
	out, err := admin(ctx, t, `SELECT datname || ' ' || pg_database_size(datname) FROM pg_database WHERE datname LIKE :'pattern' ORDER BY datname DESC;`, map[string]string{"pattern": pattern})
	undos := []protocol.Backup{}
	for _, line := range strings.Split(out, "\n") {
		name, size, _ := strings.Cut(line, " ")
		id := strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(name, prefix), "_"+hash))
		if at, ok := protocol.BackupTime(id); ok {
			var sizeBytes int64
			fmt.Sscan(size, &sizeBytes)
			undos = append(undos, protocol.Backup{ID: id, At: at, Size: sizeBytes})
		}
	}
	return undos, err
}

func (e *postgresEngine) Drop(ctx context.Context, id string) error {
	t, err := e.target(ctx)
	if err == nil {
		_, err = admin(ctx, t, `DROP DATABASE IF EXISTS :"db";`, map[string]string{"db": undoName(t.database, id)})
	}
	return err
}
