package db_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func open(path string) (*db.DB, error) {
	return db.Open(context.Background(), path, db.Options{})
}

func version(t *testing.T, d *db.DB) int {
	t.Helper()
	v, err := d.Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func latest(t *testing.T) int {
	t.Helper()
	ms, err := db.Migrations()
	if err != nil || len(ms) == 0 {
		t.Fatal("no migrations", err)
	}
	return ms[len(ms)-1].Version
}

func TestFreshInstall(t *testing.T) {
	d := dbtest.New(t)
	if v := version(t, d); v != latest(t) {
		t.Fatalf("version %d, want %d", v, latest(t))
	}
	var fk int
	if err := d.W.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	var mode string
	if err := d.R.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
}

func TestMigrationAppliesOnce(t *testing.T) {
	d := dbtest.New(t)
	base := version(t, d)
	extra := []db.Migration{{Version: base + 1, Name: "dummy", SQL: "CREATE TABLE dummy (id INTEGER PRIMARY KEY); INSERT INTO dummy DEFAULT VALUES;"}}
	for range 2 {
		if err := db.MigrateWith(context.Background(), d, extra); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	d.R.QueryRow("SELECT count(*) FROM dummy").Scan(&n)
	if n != 1 || version(t, d) != base+1 {
		t.Fatalf("rows %d version %d", n, version(t, d))
	}
}

func TestMigrationRollsBack(t *testing.T) {
	d := dbtest.New(t)
	base := version(t, d)
	for _, sql := range []string{
		"CREATE TABLE ok (id INTEGER); SELECT nope FROM missing;",
		"CREATE TABLE child (p INTEGER REFERENCES meta (key)); INSERT INTO child VALUES ('none');",
	} {
		bad := []db.Migration{{Version: base + 1, Name: "bad", SQL: sql}}
		if err := db.MigrateWith(context.Background(), d, bad); err == nil {
			t.Fatalf("%s: expected error", sql)
		}
	}
	if v := version(t, d); v != base {
		t.Fatalf("version moved to %d", v)
	}
	var n int
	d.R.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('ok', 'child')").Scan(&n)
	if n != 0 {
		t.Fatal("partial migration left behind")
	}
	var fk int
	d.W.QueryRow("PRAGMA foreign_keys").Scan(&fk)
	if fk != 1 {
		t.Fatal("foreign keys left off")
	}
}

func TestRefusesForeignDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other.sqlite")
	raw := dbtest.Raw(t, path)
	raw.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY)")
	raw.Close()
	if _, err := open(path); !errors.Is(err, db.ErrForeign) {
		t.Fatalf("err = %v", err)
	}
}

func TestRefusesNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.sqlite")
	d := dbtest.Open(t, path)
	d.W.Exec("PRAGMA user_version = 9999")
	d.Close()
	if _, err := open(path); err == nil {
		t.Fatal("opened a newer database")
	}
}

func TestSpecialCharactersInPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a?b#c%d.sqlite")
	dbtest.Open(t, path)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestTxReleasesWriterOnPanic(t *testing.T) {
	d := dbtest.New(t)
	ctx := context.Background()
	func() {
		defer func() { recover() }()
		d.Tx(ctx, func(tx *sql.Tx) error {
			tx.Exec("INSERT INTO meta (key, value) VALUES ('a', 'b')")
			panic("boom")
		})
	}()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := d.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES ('c', 'd')")
		return err
	})
	if err != nil {
		t.Fatalf("writer stuck after panic: %v", err)
	}
	var n int
	d.R.QueryRow("SELECT count(*) FROM meta WHERE key = 'a'").Scan(&n)
	if n != 0 {
		t.Fatal("panicked transaction committed")
	}
}

func TestDBFilePermissionsAndJournalValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "perm.sqlite")
	d, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("db mode = %o, want 0600", st.Mode().Perm())
	}

	if _, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "bad.sqlite"), db.Options{JournalMode: "WAL; DROP TABLE users"}); err == nil {
		t.Fatal("invalid journal mode accepted")
	}
}
