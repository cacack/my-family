package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/storage"
)

// TestImportSpoolKey: servers on different databases spool their uploads
// under different keys, and one database named two ways keeps one key, so a
// restart still removes what it left (#2169).
func TestImportSpoolKey(t *testing.T) {
	dir := t.TempDir()
	dbA := filepath.Join(dir, "a.db")
	if err := os.WriteFile(dbA, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	key := func(backend storage.Backend, location string, port int) string {
		cfg := &config.Config{Port: port}
		if backend == storage.BackendPostgres {
			cfg.DatabaseURL = location
		}
		return importSpoolKey(cfg, &storage.Stores{Backend: backend, Location: location})
	}
	a := key(storage.BackendSQLite, dbA, 8080)

	t.Chdir(dir)
	if got := key(storage.BackendSQLite, "a.db", 8081); got != a {
		t.Errorf("a.db by a relative path = %s, want %s", got, a)
	}
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(dbA, link); err == nil {
		if got := key(storage.BackendSQLite, link, 8080); got != a {
			t.Errorf("a.db through a symlink = %s, want %s", got, a)
		}
	}

	others := map[string]string{
		"another SQLite file":  key(storage.BackendSQLite, filepath.Join(dir, "b.db"), 8080),
		"PostgreSQL":           key(storage.BackendPostgres, "postgres://localhost/family", 8080),
		"another PostgreSQL":   key(storage.BackendPostgres, "postgres://localhost/other", 8080),
		"key=value PostgreSQL": key(storage.BackendPostgres, "host=localhost dbname=family_a", 8080),
		"another key=value":    key(storage.BackendPostgres, "host=localhost dbname=family_b", 8080),
		"demo on 8080":         key(storage.BackendMemory, "memory", 8080),
		"demo on 8081":         key(storage.BackendMemory, "memory", 8081),
	}
	seen := map[string]string{a: "a.db"}
	for name, k := range others {
		if len(k) != 16 {
			t.Errorf("%s: key %q, want 16 hex digits", name, k)
		}
		if prev, dup := seen[k]; dup {
			t.Errorf("%s shares key %s with %s", name, k, prev)
		}
		seen[k] = name
	}
}
