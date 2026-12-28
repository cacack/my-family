package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/testutil/exiftest"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// withStores runs f on cfg's stores.
func withStores(t *testing.T, cfg *config.Config, f func(ctx context.Context, stores *storage.Stores)) {
	t.Helper()
	stores, err := storage.Open(cfg, storage.AccessRebuild)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stores.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	f(context.Background(), stores)
}

// uploadSideways stores an Orientation 6 photo in cfg's database with the
// sideways thumbnail a release before #2024 made.
func uploadSideways(t *testing.T, cfg *config.Config) (id uuid.UUID, file []byte) {
	t.Helper()
	sideways, err := media.GenerateThumbnail(exiftest.JPEG(t, 640, 480, 0), media.DefaultThumbnailOptions())
	if err != nil {
		t.Fatal(err)
	}
	m := domain.NewMedia("Porch", "person", uuid.New())
	m.MimeType, m.Filename = "image/jpeg", "porch.jpg"
	m.FileData, m.ThumbnailData = exiftest.JPEG(t, 640, 480, 6), sideways
	m.FileSize = int64(len(m.FileData))
	created := domain.NewMediaCreated(m)
	withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
		if err := repository.CheckReadModelSchema(ctx, stores.Events, stores.ReadModel); err != nil { // stamps a new database
			t.Fatal(err)
		}
		if err := stores.Events.Append(ctx, m.ID, "Media", []domain.Event{created}, -1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
		if err := repository.NewProjector(stores.ReadModel, stores.Branches).Project(ctx, created, 1, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
	})
	return m.ID, m.FileData
}

// TestRegenerateThumbnails (#2029): the command turns a sideways thumbnail
// upright by appending one event, once, and a rebuild gives the same one.
func TestRegenerateThumbnails(t *testing.T) {
	for name, database := range map[string]func(t *testing.T) *config.Config{
		"sqlite": func(t *testing.T) *config.Config {
			return &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}
		},
		"postgres": func(t *testing.T) *config.Config { return &config.Config{DatabaseURL: pgtest.NewDatabase(t)} },
	} {
		for _, inDirectory := range []bool{false, true} {
			where := "/in the database"
			if inDirectory {
				where = "/with MEDIA_DIR"
			}
			t.Run(name+where, func(t *testing.T) {
				cfg := database(t)
				id, file := uploadSideways(t, cfg)
				if inDirectory {
					cfg.MediaDir = t.TempDir()
					if err := os.Mkdir(filepath.Join(cfg.MediaDir, "files"), 0o700); err != nil {
						t.Fatal(err)
					}
				}

				// state returns the log and the thumbnail as served.
				state := func(rebuild bool) (log []repository.StoredEvent, thumbnail []byte) {
					t.Helper()
					withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
						if err := stores.OpenMediaDir(ctx, cfg); err != nil {
							t.Fatal(err)
						}
						if rebuild {
							if _, err := stores.RebuildReadModel(ctx); err != nil {
								t.Fatal(err)
							}
						}
						var err error
						if log, err = stores.Events.ReadAll(ctx, 0, 100); err != nil {
							t.Fatal(err)
						}
						row, err := stores.ReadModel.GetMediaWithData(ctx, domain.MainBranchID, id)
						if err != nil || row == nil || !bytes.Equal(row.FileData, file) {
							t.Fatalf("the stored original changed (%v)", err)
						}
						content, err := stores.ReadModel.GetMediaThumbnail(ctx, domain.MainBranchID, id)
						if err != nil {
							t.Fatal(err)
						}
						thumbnail = content.Data
						if content.Hash != "" {
							if thumbnail, err = stores.MediaFiles().Get(content.Hash); err != nil {
								t.Fatal(err)
							}
						}
					})
					return log, thumbnail
				}
				uploaded, sideways := state(false)
				if w, h, _ := media.ImageSize(sideways); w <= h {
					t.Fatalf("the thumbnail is %dx%d before the run, want it sideways", w, h)
				}

				var out bytes.Buffer
				if err := regenerateThumbnails(context.Background(), cfg, &out); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(out.String(), "Regenerated 1 thumbnail(s)") {
					t.Errorf("output = %q", out.String())
				}
				log, upright := state(false)
				if len(log) != 2 || log[1].EventType != "MediaThumbnailRegenerated" || !bytes.Equal(log[0].Data, uploaded[0].Data) {
					t.Fatalf("log = %d events, want the upload untouched and one more", len(log))
				}
				if inDirectory && bytes.Contains(log[1].Data, []byte("thumbnail_data")) {
					t.Error("the event holds the thumbnail's bytes, want a hash")
				}
				shownW, shownH, _ := media.ImageSize(file) // 480x640
				if w, h, ok := media.ImageSize(upright); !ok || w*shownH != h*shownW {
					t.Errorf("thumbnail is %dx%d, want the shape of the %dx%d displayed frame", w, h, shownW, shownH)
				}

				if log, rebuilt := state(true); len(log) != 2 || !bytes.Equal(rebuilt, upright) {
					t.Errorf("a rebuild gives another thumbnail, or appended to the %d events", len(log))
				}
				out.Reset()
				if err := regenerateThumbnails(context.Background(), cfg, &out); err != nil {
					t.Fatal(err)
				}
				if log, _ := state(false); len(log) != 2 || !strings.Contains(out.String(), "Regenerated 0 thumbnail(s)") {
					t.Errorf("a second run left %d events and said %q, want 2 and none regenerated", len(log), out.String())
				}
			})
		}
	}
}

// TestRegenerateThumbnails_Refusals: the command changes nothing where it
// cannot tell what to do, or would lose what it makes.
func TestRegenerateThumbnails_Refusals(t *testing.T) {
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}
	id, _ := uploadSideways(t, cfg)
	run := func(cfg config.Config) error { return regenerateThumbnails(context.Background(), &cfg, io.Discard) }

	t.Setenv("SQLITE_PATH", cfg.SQLitePath)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("MEDIA_DIR", "")
	t.Setenv("DEMO_MODE", "true")
	if err := runRegenerateThumbnails(nil, io.Discard); !errors.Is(err, errRegenerateThumbnailsMemory) {
		t.Errorf("in demo mode: %v", err)
	}
	if err := runRegenerateThumbnails([]string{"now"}, io.Discard); err == nil || err.Error() != regenerateThumbnailsUsage {
		t.Errorf("with an argument: %v, want the usage", err)
	}
	unmounted := *cfg
	unmounted.MediaDir = t.TempDir()
	if err := run(unmounted); err == nil || !strings.Contains(err.Error(), "mount it") {
		t.Errorf("with a MEDIA_DIR no server used: %v, want a refusal", err)
	}

	server, err := storage.Open(cfg, storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(*cfg); !errors.Is(err, storage.ErrServerRunning) {
		t.Errorf("while a server runs: %v, want ErrServerRunning", err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}

	withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
		if err := stores.ReadModel.SetSchemaVersion(ctx, 1); err != nil {
			t.Fatal(err)
		}
	})
	if err := run(*cfg); !errors.Is(err, repository.ErrReadModelSchemaMismatch) {
		t.Errorf("on an older read model: %v, want ErrReadModelSchemaMismatch", err)
	}
	withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
		if err := stores.ReadModel.SetSchemaVersion(ctx, repository.ReadModelSchemaVersion); err != nil {
			t.Fatal(err)
		}
		repository.ReportProjectionFailure(ctx, stores.ReadModel, domain.NewMediaDeleted(id, ""), 2, domain.MainBranchID, errors.New("failed"))
	})
	if err := run(*cfg); err == nil || !strings.Contains(err.Error(), "myfamily rebuild") {
		t.Errorf("behind the log: %v, want it to ask for a rebuild", err)
	}

	withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
		log, err := stores.Events.ReadAll(ctx, 0, 100)
		if err != nil || len(log) != 1 {
			t.Errorf("the log holds %d events, %v, want only the upload", len(log), err)
		}
	})
}

// TestRegenerateThumbnails_UnprojectedEvent: an event a stopped server stored
// and did not project leaves no failure on record, so the conflict says that a
// rebuild is needed first, and with it the command finishes.
func TestRegenerateThumbnails_UnprojectedEvent(t *testing.T) {
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}
	id, _ := uploadSideways(t, cfg)
	withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
		ahead := domain.NewMediaUpdated(id, map[string]any{"title": "Not projected"})
		if err := stores.Events.Append(ctx, id, "Media", []domain.Event{ahead}, 1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
	})
	err := regenerateThumbnails(context.Background(), cfg, io.Discard)
	if !errors.Is(err, repository.ErrConcurrencyConflict) || !strings.Contains(err.Error(), "myfamily rebuild") {
		t.Errorf("err = %v, want a conflict that asks for a rebuild", err)
	}
	withStores(t, cfg, func(ctx context.Context, stores *storage.Stores) {
		if _, err := stores.RebuildReadModel(ctx); err != nil {
			t.Fatal(err)
		}
	})
	if err := regenerateThumbnails(context.Background(), cfg, io.Discard); err != nil {
		t.Errorf("after a rebuild: %v", err)
	}
}

// TestListMedia names the items an operator has to look at.
func TestListMedia(t *testing.T) {
	var out bytes.Buffer
	listMedia(&out, "%d missing:", nil)
	if out.Len() != 0 {
		t.Errorf("none = %q, want nothing", out.String())
	}
	listMedia(&out, "%d missing:", []uuid.UUID{uuid.Nil})
	if want := "1 missing:\n  media " + uuid.Nil.String() + "\n"; out.String() != want {
		t.Errorf("one = %q, want %q", out.String(), want)
	}
}
