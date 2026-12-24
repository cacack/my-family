package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
)

// mediaDatabase is a database in open mode whose tree holds one uploaded PDF,
// stored in a media directory, that a stopped server left.
func mediaDatabase(t *testing.T) *config.Config {
	t.Helper()
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "source.db"), MediaDir: t.TempDir(), AuthMode: config.AuthModeOpen}
	stores, err := storage.Open(cfg, storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	var logged bytes.Buffer
	server, err := newAPIServer(cfg, stores, nil, log.New(&logged, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), cfg.MediaDir) {
		t.Errorf("start-up log %q does not name the media directory", logged.String())
	}
	person := domain.NewPerson("Ada", "Media")
	created := domain.NewPersonCreated(person)
	ctx := context.Background()
	if err := stores.Events.Append(ctx, person.ID, "Person", []domain.Event{created}, -1, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	if err := repository.NewProjector(stores.ReadModel, stores.Branches).Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatal(err)
	}
	if rec := uploadPDF(t, server.Echo(), person.ID); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	return cfg
}

func uploadPDF(t *testing.T, server http.Handler, person uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "deed.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(part, "%PDF-1.4\n%%EOF\n")
	_ = form.WriteField("title", "Deed")
	_ = form.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/persons/"+person.String()+"/media", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	return rec
}

// TestServe_RefusesWithoutMediaDir: `serve` names the setting when the tree's
// uploads are files it was not told where to find (ADR-020 §3).
func TestServe_RefusesWithoutMediaDir(t *testing.T) {
	cfg := mediaDatabase(t)
	t.Setenv("SQLITE_PATH", cfg.SQLitePath)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DEMO_MODE", "")
	t.Setenv("AUTH_MODE", "open")
	for label, dir := range map[string]string{"unset": "", "without files/": t.TempDir()} {
		t.Setenv("MEDIA_DIR", dir)
		if err := runServer(); err == nil || !strings.Contains(err.Error(), "MEDIA_DIR") {
			t.Errorf("serve with MEDIA_DIR %s = %v, want a refusal naming it", label, err)
		}
	}
	// A rebuild reads no file, so it needs none.
	if err := runRebuild(); err != nil {
		t.Errorf("rebuild: %v", err)
	}
}

// TestBackupRestore_MediaFiles: backup, verify-backup and restore say how many
// media files the archive holds, and how many are missing (ADR-020 §6).
func TestBackupRestore_MediaFiles(t *testing.T) {
	ctx := context.Background()
	cfg := mediaDatabase(t)
	archive := filepath.Join(t.TempDir(), "backup.zip")
	outputs := func(archive string, target *config.Config) map[string]string {
		t.Helper()
		var backedUp, verified, restored bytes.Buffer
		if err := writeBackup(ctx, cfg, archive, &backedUp); err != nil {
			t.Fatalf("backup: %v", err)
		}
		if err := runVerifyBackup([]string{archive}, &verified); err != nil {
			t.Fatalf("verify-backup: %v", err)
		}
		if err := restoreBackup(ctx, target, archive, &restored); err != nil {
			t.Fatalf("restore: %v", err)
		}
		return map[string]string{"backup": backedUp.String(), "verify-backup": verified.String(), "restore": restored.String()}
	}
	target := func() *config.Config {
		return &config.Config{SQLitePath: filepath.Join(t.TempDir(), "restored.db"), MediaDir: t.TempDir()}
	}

	for name, out := range outputs(archive, target()) {
		if !strings.Contains(out, "Media files in it: 1,") || strings.Contains(out, "WARNING") {
			t.Errorf("%s says %q, want 1 media file and no warning", name, out)
		}
	}

	if err := os.RemoveAll(filepath.Join(cfg.MediaDir, "files")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cfg.MediaDir, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, out := range outputs(filepath.Join(t.TempDir(), "lost.zip"), target()) {
		if !strings.Contains(out, "not in it: 1.") {
			t.Errorf("%s says %q, want a warning of 1 missing file", name, out)
		}
		if name == "restore" && !strings.Contains(out, "MEDIA_DIR lacks: 1.") {
			t.Errorf("restore says %q, want what MEDIA_DIR lacks", out)
		}
	}
}

// TestBackupRestore_WithoutMedia: backup, verify-backup and restore each say
// that an archive was made without the uploads, and restore says what
// MEDIA_DIR lacks (#2249).
func TestBackupRestore_WithoutMedia(t *testing.T) {
	ctx := context.Background()
	cfg := mediaDatabase(t)
	stores, err := storage.Open(cfg, storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(stores.Settings.SetBackupIncludesMedia(ctx, false), stores.Close()); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "backup.zip")
	var backedUp, verified, bare, beside bytes.Buffer
	if err := writeBackup(ctx, cfg, archive, &backedUp); err != nil {
		t.Fatalf("backup: %v", err)
	}
	if err := runVerifyBackup([]string{archive}, &verified); err != nil {
		t.Fatalf("verify-backup: %v", err)
	}
	for out, mediaDir := range map[*bytes.Buffer]string{&bare: t.TempDir(), &beside: cfg.MediaDir} {
		target := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "restored.db"), MediaDir: mediaDir}
		if err := restoreBackup(ctx, target, archive, out); err != nil {
			t.Fatalf("restore: %v", err)
		}
	}
	for name, out := range map[string]string{"backup": backedUp.String(), "verify-backup": verified.String(),
		"restore": bare.String(), "restore beside the files": beside.String()} {
		if !strings.Contains(out, "Uploaded files are NOT in it") || !strings.Contains(out, "refers to 1 media file") {
			t.Errorf("%s says %q, want that the uploads are not in it", name, out)
		}
	}
	if !strings.Contains(bare.String(), "MEDIA_DIR lacks: 1.") {
		t.Errorf("restore says %q, want what MEDIA_DIR lacks", bare.String())
	}
	if !strings.Contains(beside.String(), "MEDIA_DIR holds every media file") {
		t.Errorf("restore beside the files says %q, want that none is lacking", beside.String())
	}
}
