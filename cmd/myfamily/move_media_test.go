package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// uploadIntoDatabase stores one upload in cfg's database, as a server without
// MEDIA_DIR does, and creates files/ in its MEDIA_DIR, as a server with it does.
func uploadIntoDatabase(t *testing.T, cfg *config.Config) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(cfg.MediaDir, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	inDatabase := *cfg
	inDatabase.MediaDir = ""
	stores, err := storage.Open(&inDatabase, storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	person := domain.NewPerson("Ada", "Media")
	m := domain.NewMedia("Deed", "person", person.ID)
	m.MimeType, m.Filename, m.FileData = "application/pdf", "deed.pdf", []byte("%PDF-1.4\n%%EOF\n")
	m.FileSize = int64(len(m.FileData))
	created := domain.NewMediaCreated(m)
	ctx := context.Background()
	if err := stores.Events.Append(ctx, m.ID, "media", []domain.Event{created}, -1, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	if err := repository.NewProjector(stores.ReadModel, stores.Branches).Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatal(err)
	}
}

// eventsWithBytes counts the events in cfg's log that hold a file's bytes.
func eventsWithBytes(t *testing.T, cfg *config.Config) int {
	t.Helper()
	stores, err := storage.Open(cfg, storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	events, err := stores.Events.ReadAll(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := range events {
		if bytes.Contains(events[i].Data, []byte(`"file_data"`)) {
			n++
		}
	}
	return n
}

// TestMoveMedia_Command: move-media refuses without --confirm, MEDIA_DIR or the
// database to itself, and nothing but it moves the files (ADR-020 §4).
func TestMoveMedia_Command(t *testing.T) {
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db"), MediaDir: t.TempDir(), AuthMode: config.AuthModeOpen}
	t.Setenv("SQLITE_PATH", cfg.SQLitePath)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DEMO_MODE", "")
	t.Setenv("AUTH_MODE", "open")
	t.Setenv("MEDIA_DIR", "")
	uploadIntoDatabase(t, cfg)

	refused := func(label string, args []string, wants ...string) {
		t.Helper()
		err := runMoveMedia(args, io.Discard)
		for _, want := range wants {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, want a refusal saying %q", label, err, want)
			}
		}
	}
	refused("without MEDIA_DIR", []string{"--confirm"}, "MEDIA_DIR is not set")
	t.Setenv("MEDIA_DIR", cfg.MediaDir)
	refused("without --confirm", nil, "cannot be undone without a backup", "myfamily backup", "--confirm")
	refused("with another flag", []string{"--yes"}, moveMediaUsage)
	refused("with an extra argument", []string{"--confirm", "now"}, moveMediaUsage)

	stores, err := storage.Open(cfg, storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newAPIServer(cfg, stores, nil, log.New(io.Discard, "", 0)); err != nil {
		t.Fatal(err)
	}
	if err := runMoveMedia([]string{"--confirm"}, io.Discard); !errors.Is(err, storage.ErrServerRunning) {
		t.Errorf("while a server runs: %v, want ErrServerRunning", err)
	}
	if err := stores.Close(); err != nil {
		t.Fatal(err)
	}
	if err := runRebuild(); err != nil {
		t.Fatal(err)
	}
	if n := eventsWithBytes(t, cfg); n != 1 {
		t.Fatalf("%d events hold bytes before the move, want 1: a refusal, a start or a rebuild moved them", n)
	}

	var out bytes.Buffer
	if err := runMoveMedia([]string{"--confirm"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 event(s) changed", cfg.MediaDir, cfg.SQLitePath, "only copy"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q does not say %q", out.String(), want)
		}
	}
	if strings.Contains(out.String(), "WARNING") || strings.Contains(out.String(), "VACUUM") {
		t.Errorf("output %q, want no warning and no step left on SQLite", out.String())
	}
	if n := eventsWithBytes(t, cfg); n != 0 {
		t.Errorf("%d events hold bytes after the move", n)
	}

	out.Reset()
	if err := runMoveMedia([]string{"--confirm"}, &out); err != nil || !strings.Contains(out.String(), "nothing to move") {
		t.Errorf("a second run = %q, %v; want nothing to move", out.String(), err)
	}
}

// TestMoveMedia_CommandPostgres: on PostgreSQL the operator is told how to
// reclaim the space.
func TestMoveMedia_CommandPostgres(t *testing.T) {
	cfg := &config.Config{DatabaseURL: pgtest.NewDatabase(t), MediaDir: t.TempDir()}
	uploadIntoDatabase(t, cfg)
	var out bytes.Buffer
	if err := moveMedia(context.Background(), cfg, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "VACUUM FULL events") {
		t.Errorf("output %q does not name VACUUM FULL events", out.String())
	}
}
