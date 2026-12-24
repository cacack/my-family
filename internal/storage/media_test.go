package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/backup"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// mediaConfigs returns a config of a new database of each SQL backend.
func mediaConfigs() map[Backend]func(t *testing.T) *config.Config {
	return map[Backend]func(t *testing.T) *config.Config{
		BackendSQLite: func(t *testing.T) *config.Config {
			return &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}
		},
		BackendPostgres: func(t *testing.T) *config.Config {
			return &config.Config{DatabaseURL: pgtest.NewDatabase(t)}
		},
	}
}

// eachMediaBackend runs test on a new database of each SQL backend.
func eachMediaBackend(t *testing.T, test func(t *testing.T, cfg *config.Config)) {
	for backend, newConfig := range mediaConfigs() {
		t.Run(string(backend), func(t *testing.T) { test(t, newConfig(t)) })
	}
}

// openMedia opens cfg's stores as `serve` does.
func openMedia(cfg *config.Config) (*Stores, error) {
	stores, err := Open(cfg, AccessServe)
	if err != nil {
		return nil, err
	}
	if err := stores.OpenMediaDir(context.Background(), cfg); err != nil {
		return nil, errors.Join(err, stores.Close())
	}
	return stores, nil
}

// serveMedia opens cfg's stores as `serve` does and returns a server on them.
func serveMedia(t *testing.T, cfg *config.Config) (*api.Server, *Stores) {
	t.Helper()
	stores, err := openMedia(cfg)
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return mediaServer(stores), stores
}

func mediaServer(stores *Stores) *api.Server {
	opts := []api.ServerOption{api.WithBranchStore(stores.Branches), api.WithSettingsStore(stores.Settings),
		api.WithTreeTransactor(stores.Transactor), api.WithEmptyTree(stores.EmptyTree),
		api.WithBackup(stores.CheckBackup, func(ctx context.Context, full bool, w io.Writer) error {
			_, err := stores.Backup(ctx, full, w, "test")
			return err
		})}
	if files := stores.MediaFiles(); files != nil {
		opts = append(opts, api.WithMediaFiles(files))
	}
	return api.NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen},
		stores.Events, stores.ReadModel, stores.Snapshots, nil, opts...)
}

// photo returns a PNG no other shade gives.
func photo(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := range 40 {
		for y := range 30 {
			img.Set(x, y, color.RGBA{R: shade, G: uint8(x), B: uint8(y), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sendFile sends file as a multipart form.
func sendFile(t *testing.T, server *api.Server, method, path string, file []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(file)
	_ = form.WriteField("title", "Photo")
	_ = form.Close()
	req := httptest.NewRequest(method, path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	return rec
}

// upload uploads file for person and returns the item.
func upload(t *testing.T, server *api.Server, person, query string, file []byte) map[string]any {
	t.Helper()
	rec := sendFile(t, server, http.MethodPost, "/api/v1/persons/"+person+"/media"+query, file)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	item := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	return item
}

func fetch(server *api.Server, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	return rec
}

// served is what the server answers for an item's file and thumbnail.
type served struct{ content, thumbnail string }

func servedMedia(t *testing.T, server *api.Server, id, query string) served {
	t.Helper()
	var bodies [2]string
	for i, part := range []string{"content", "thumbnail"} {
		rec := fetch(server, "/api/v1/media/"+id+"/"+part+query)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s%s of %s: %d %s", part, query, id, rec.Code, rec.Body)
		}
		bodies[i] = rec.Body.String()
	}
	return served{bodies[0], bodies[1]}
}

// importedReference logs a media item with no file, as a GEDCOM import does.
func importedReference(t *testing.T, stores *Stores, person string) string {
	t.Helper()
	ctx := context.Background()
	m := domain.NewMedia("Reference", "person", uuid.MustParse(person))
	m.Files = []domain.MediaFile{{Path: "photos/reference.png"}}
	created := domain.NewMediaCreated(m)
	if err := stores.Events.Append(ctx, m.ID, "media", []domain.Event{created}, -1, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	if err := repository.NewProjector(stores.ReadModel, stores.Branches).Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatal(err)
	}
	return m.ID.String()
}

// assertStored expects every stored media row and media event with a file to
// hold its hash, name a file under dir, and hold no bytes.
func assertStored(t *testing.T, stores *Stores, dir string, rows int) {
	t.Helper()
	bytesStored, hashed := 0, 0
	if err := stores.db.QueryRow(`SELECT COUNT(file_data) + COUNT(thumbnail_data), COUNT(content_hash) FROM media`).Scan(&bytesStored, &hashed); err != nil {
		t.Fatal(err)
	}
	if bytesStored != 0 || hashed != rows {
		t.Errorf("media rows hold %d files' bytes and %d hashes, want none and %d", bytesStored, hashed, rows)
	}
	events, err := stores.Events.ReadAll(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	references := 0
	for _, stored := range events {
		var e struct {
			FileData      []byte `json:"file_data"`
			ThumbnailData []byte `json:"thumbnail_data"`
			ContentHash   string `json:"content_hash"`
			ThumbnailHash string `json:"thumbnail_hash"`
		}
		if err := json.Unmarshal(stored.Data, &e); err != nil {
			t.Fatal(err)
		}
		if e.FileData != nil || e.ThumbnailData != nil {
			t.Errorf("%s holds bytes", stored.EventType)
		}
		for _, hash := range []string{e.ContentHash, e.ThumbnailHash} {
			if hash == "" {
				continue
			}
			references++
			data, err := os.ReadFile(filepath.Join(dir, "files", hash[:2], hash))
			if err != nil || mediafiles.Hash(data) != hash {
				t.Errorf("%s: file %s: %v", stored.EventType, hash, err)
			}
		}
	}
	if references < 2*rows {
		t.Errorf("events hold %d hashes, want at least %d", references, 2*rows)
	}
}

// TestMediaDir_StoresFiles walks an upload, an attached file, a file handed on
// within a media group and a research branch's upload through a server with
// MEDIA_DIR set: each is a file under its hash, neither the row nor the event
// holds its bytes, and it is served as before, after a branch merge and after a
// rebuild too. No response names a hash (ADR-020 §1, §2, §5).
func TestMediaDir_StoresFiles(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		cfg.MediaDir = t.TempDir()
		server, stores := serveMedia(t, cfg)
		ada, grace := createPerson(t, server, "Ada", "Media"), createPerson(t, server, "Grace", "Media")
		want := map[string]string{}

		one := photo(t, 1)
		item := upload(t, server, ada, "", one)
		id := item["id"].(string)
		if item["has_content"] != true || item["has_thumbnail"] != true || item["file_size"] != float64(len(one)) {
			t.Errorf("upload = %v, want content, a thumbnail and its size", item)
		}
		want[id] = string(one)

		reference := importedReference(t, stores, ada)
		attached := photo(t, 2)
		if rec := sendFile(t, server, http.MethodPut, "/api/v1/media/"+reference+"/content", attached); rec.Code != http.StatusOK {
			t.Fatalf("attach: %d %s", rec.Code, rec.Body)
		}
		want[reference] = string(attached)

		// Grace shows Ada's photo; deleting Ada's item hands the file on.
		handed := photo(t, 3)
		holder := upload(t, server, ada, "", handed)
		heir := mustDo(t, server, http.MethodPost, fmt.Sprintf("/api/v1/media/%v/links", holder["id"]),
			fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, grace), http.StatusCreated)["id"].(string)
		holderNow := mustDo(t, server, http.MethodGet, fmt.Sprintf("/api/v1/media/%v", holder["id"]), "", http.StatusOK)
		mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/media/%v?version=%v", holder["id"], holderNow["version"]), "", http.StatusNoContent)
		want[heir] = string(handed)

		branch := mustDo(t, server, http.MethodPost, "/api/v1/branches", `{"name":"research"}`, http.StatusCreated)["id"].(string)
		onBranch := photo(t, 4)
		branchItem := upload(t, server, ada, "?branch="+branch, onBranch)["id"].(string)
		if got := servedMedia(t, server, branchItem, "?branch="+branch); got.content != string(onBranch) {
			t.Errorf("the branch serves %d bytes, want %d", len(got.content), len(onBranch))
		}
		mustDo(t, server, http.MethodPost, "/api/v1/branches/"+branch+"/merge", "{}", http.StatusOK)
		want[branchItem] = string(onBranch)

		before := map[string]served{}
		for id, content := range want {
			before[id] = servedMedia(t, server, id, "")
			if before[id].content != content {
				t.Errorf("media %s serves %d bytes, want %d", id, len(before[id].content), len(content))
			}
		}
		assertStored(t, stores, cfg.MediaDir, len(want))

		// No response and no history entry names a file.
		paths := []string{"/api/v1/history", "/api/v1/persons/" + ada + "/media", "/api/v1/persons/" + ada + "/history"}
		for id := range want {
			paths = append(paths, "/api/v1/media/"+id, "/api/v1/media/"+id+"/history")
		}
		for _, path := range paths {
			body := fetch(server, path).Body.String()
			if strings.Contains(body, "_hash") {
				t.Errorf("GET %s names a hash field: %s", path, body)
			}
			for _, content := range want {
				if strings.Contains(body, mediafiles.Hash([]byte(content))) {
					t.Errorf("GET %s holds a hash", path)
				}
			}
		}

		if err := stores.Close(); err != nil {
			t.Fatal(err)
		}
		rebuilding, err := Open(cfg, AccessRebuild) // needs no media directory
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rebuilding.RebuildReadModel(context.Background()); err != nil {
			t.Fatalf("rebuild: %v", err)
		}
		if err := rebuilding.Close(); err != nil {
			t.Fatal(err)
		}
		server, stores = serveMedia(t, cfg)
		for id := range want {
			if servedMedia(t, server, id, "") != before[id] {
				t.Errorf("media %s is served differently after a rebuild", id)
			}
		}
		assertStored(t, stores, cfg.MediaDir, len(want))
	})
}

// TestMediaDir_KeepsDatabaseMedia: setting MEDIA_DIR moves nothing already in
// the database and serves it as before (ADR-020 §4 is #2248).
func TestMediaDir_KeepsDatabaseMedia(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		server, stores := serveMedia(t, cfg)
		if stores.MediaFiles() != nil {
			t.Error("MediaFiles without MEDIA_DIR is not nil")
		}
		ada := createPerson(t, server, "Ada", "Media")
		id := upload(t, server, ada, "", photo(t, 1))["id"].(string)
		before := servedMedia(t, server, id, "")
		inDatabase := func(stores *Stores) (rows, events int) {
			t.Helper()
			if err := stores.db.QueryRow(`SELECT COUNT(*) FROM media WHERE id = '` + id + `' AND file_data IS NOT NULL AND thumbnail_data IS NOT NULL AND content_hash IS NULL AND thumbnail_hash IS NULL`).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			stored, err := stores.Events.ReadStream(context.Background(), uuid.MustParse(id))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range stored {
				if bytes.Contains(e.Data, []byte(`"file_data"`)) && !bytes.Contains(e.Data, []byte("_hash")) {
					events++
				}
			}
			return rows, events
		}
		if rows, events := inDatabase(stores); rows != 1 || events != 1 {
			t.Fatalf("without MEDIA_DIR: %d rows and %d events hold bytes, want 1 and 1", rows, events)
		}
		if err := stores.Close(); err != nil {
			t.Fatal(err)
		}

		cfg.MediaDir = t.TempDir()
		server, stores = serveMedia(t, cfg)
		if servedMedia(t, server, id, "") != before {
			t.Error("the item is served differently once MEDIA_DIR is set")
		}
		if rows, events := inDatabase(stores); rows != 1 || events != 1 {
			t.Errorf("with MEDIA_DIR: %d rows and %d events hold bytes, want 1 and 1", rows, events)
		}
		if entries, err := os.ReadDir(filepath.Join(cfg.MediaDir, "files")); err != nil || len(entries) != 0 {
			t.Errorf("files/ holds %d entries, %v; want it there and empty", len(entries), err)
		}
	})
}

// TestMediaDir_FailedWriteAppendsNothing: with files/ gone, as when the volume
// is unmounted while the server runs, an upload fails, logs nothing and does
// not create files/ again.
func TestMediaDir_FailedWriteAppendsNothing(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		cfg.MediaDir = t.TempDir()
		server, stores := serveMedia(t, cfg)
		ada := createPerson(t, server, "Ada", "Media")
		reference := importedReference(t, stores, ada)
		if err := os.Remove(filepath.Join(cfg.MediaDir, "files")); err != nil {
			t.Fatal(err)
		}
		count := func() int {
			events, err := stores.Events.ReadAll(context.Background(), 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			return len(events)
		}
		before := count()
		if rec := sendFile(t, server, http.MethodPost, "/api/v1/persons/"+ada+"/media", photo(t, 1)); rec.Code != http.StatusInternalServerError {
			t.Errorf("upload: %d %s, want 500", rec.Code, rec.Body)
		}
		if rec := sendFile(t, server, http.MethodPut, "/api/v1/media/"+reference+"/content", photo(t, 1)); rec.Code != http.StatusInternalServerError {
			t.Errorf("attach: %d %s, want 500", rec.Code, rec.Body)
		}
		if after := count(); after != before {
			t.Errorf("the failed uploads logged %d events", after-before)
		}
		if _, err := os.Stat(filepath.Join(cfg.MediaDir, "files")); err == nil {
			t.Error("an upload created files/")
		}
		// The lock is free again.
		release, err := stores.mediaLock.lockAll(context.Background())
		if err != nil {
			t.Fatalf("lockAll after the failed uploads: %v", err)
		}
		release()
	})
}

// TestMediaDir_MissingFile: an item whose file is gone is still listed as
// having one, and its content and thumbnail are not found rather than an error
// (ADR-020 §5).
func TestMediaDir_MissingFile(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		cfg.MediaDir = t.TempDir()
		server, _ := serveMedia(t, cfg)
		ada := createPerson(t, server, "Ada", "Media")
		file := photo(t, 1)
		id := upload(t, server, ada, "", file)["id"].(string)
		assertMissing := func(label string) {
			t.Helper()
			rec := fetch(server, "/api/v1/media/"+id+"/content")
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"file_missing"`) {
				t.Errorf("%s: content = %d %s, want 404 file_missing", label, rec.Code, rec.Body)
			}
		}

		hash := mediafiles.Hash(file)
		path := filepath.Join(cfg.MediaDir, "files", hash[:2], hash)
		if err := os.WriteFile(path, file[:10], 0o600); err != nil {
			t.Fatal(err)
		}
		assertMissing("a file of another size")

		if err := os.RemoveAll(filepath.Join(cfg.MediaDir, "files")); err != nil {
			t.Fatal(err)
		}
		assertMissing("no file")
		if rec := fetch(server, "/api/v1/media/"+id+"/thumbnail"); rec.Code != http.StatusNotFound {
			t.Errorf("thumbnail = %d %s, want 404", rec.Code, rec.Body)
		}
		if item := mustDo(t, server, http.MethodGet, "/api/v1/media/"+id, "", http.StatusOK); item["has_content"] != true {
			t.Errorf("item = %v, want has_content true", item)
		}
		// Tagging the photo goes on without its bytes to check the box against.
		mustDo(t, server, http.MethodPost, "/api/v1/media/"+id+"/tags", `{"left":1,"top":1,"width":5,"height":5}`, http.StatusCreated)
	})
}

// TestOpenMediaDir_Refusals: `serve` refuses a MEDIA_DIR it cannot store files
// in, and, once any event on any branch refers to a file, an unset one or one
// without files/, even with no media row left (ADR-020 §3).
func TestOpenMediaDir_Refusals(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		root := t.TempDir()
		notADir := filepath.Join(root, "file")
		if err := os.WriteFile(notADir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		refused := func(label, dir string) {
			t.Helper()
			changed := *cfg
			changed.MediaDir = dir
			stores, err := openMedia(&changed)
			if err == nil {
				_ = stores.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "MEDIA_DIR") {
				t.Errorf("%s: err = %v, want a refusal naming MEDIA_DIR", label, err)
			}
		}
		refused("a missing directory", filepath.Join(root, "nothing"))
		refused("a file", notADir)
		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			for _, unwritable := range []string{"", "files"} {
				dir := t.TempDir()
				if unwritable != "" {
					if err := os.Mkdir(filepath.Join(dir, unwritable), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chmod(filepath.Join(dir, unwritable), 0o500); err != nil {
					t.Fatal(err)
				}
				refused("unwritable "+unwritable, dir)
				_ = os.Chmod(filepath.Join(dir, unwritable), 0o700)
			}
		}

		// Upload on a branch, then delete the item, which purges its row.
		cfg.MediaDir = t.TempDir()
		server, stores := serveMedia(t, cfg)
		ada := createPerson(t, server, "Ada", "Media")
		branch := mustDo(t, server, http.MethodPost, "/api/v1/branches", `{"name":"research"}`, http.StatusCreated)["id"].(string)
		item := upload(t, server, ada, "?branch="+branch, photo(t, 1))
		mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/media/%v?branch=%s&version=%v", item["id"], branch, item["version"]), "", http.StatusNoContent)
		if _, err := stores.db.Exec(`DELETE FROM media`); err != nil {
			t.Fatal(err)
		}
		if err := stores.Close(); err != nil {
			t.Fatal(err)
		}
		refused("unset once the log refers to files", "")
		empty := t.TempDir()
		refused("no files/ once the log refers to files", empty)
		if _, err := os.Stat(filepath.Join(empty, "files")); err == nil {
			t.Error("a refused start created files/")
		}

		// An operator whose files are lost starts with an empty files/.
		if err := os.Mkdir(filepath.Join(empty, "files"), 0o700); err != nil {
			t.Fatal(err)
		}
		cfg.MediaDir = empty
		serveMedia(t, cfg)
	})
}

// TestOpenMediaDir_Memory: demo mode ignores MEDIA_DIR, even one that is not
// there.
func TestOpenMediaDir_Memory(t *testing.T) {
	stores := OpenMemory()
	if err := stores.OpenMediaDir(context.Background(), &config.Config{DemoMode: true, MediaDir: filepath.Join(t.TempDir(), "nothing")}); err != nil {
		t.Fatalf("OpenMediaDir: %v", err)
	}
	if stores.MediaFiles() != nil {
		t.Error("demo mode opened a media directory")
	}
	if left, err := stores.EmptyTree(context.Background(), noBefore); err != nil || left != 0 {
		t.Errorf("EmptyTree = %d, %v", left, err)
	}
}

func TestOpenMediaDir_DatabaseFails(t *testing.T) {
	stores := accountBackends()[BackendSQLite](t)
	t.Cleanup(func() { _ = stores.Close() })
	if err := stores.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stores.OpenMediaDir(context.Background(), &config.Config{MediaDir: t.TempDir()}); err == nil {
		t.Error("OpenMediaDir on a closed database: want an error")
	}
}

// shortMediaLockWait makes Empty tree refuse a held media lock at once.
func shortMediaLockWait(t *testing.T) {
	t.Helper()
	wait := mediaLockWait
	mediaLockWait = 100 * time.Millisecond
	t.Cleanup(func() { mediaLockWait = wait })
}

// TestEmptyTree_Media deletes the media files with the tree and reports the
// ones it could not delete.
func TestEmptyTree_Media(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		cfg.MediaDir = t.TempDir()
		server, stores := serveMedia(t, cfg)
		files := filepath.Join(cfg.MediaDir, "files")
		ada := createPerson(t, server, "Ada", "Media")
		upload(t, server, ada, "", photo(t, 1))
		if err := os.WriteFile(filepath.Join(cfg.MediaDir, "tmp", "upload-crashed"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		result := mustDo(t, server, http.MethodPost, "/api/v1/tree/empty", `{"confirm":"empty tree"}`, http.StatusOK)
		if result["media_files_left"] != float64(0) {
			t.Errorf("result = %v, want no media files left", result)
		}
		for _, dir := range []string{files, filepath.Join(cfg.MediaDir, "tmp")} {
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("%s holds %d entries, %v; want it kept, empty", dir, len(entries), err)
			}
		}

		// The emptied tree takes uploads again.
		ada = createPerson(t, server, "Ada", "Again")
		upload(t, server, ada, "", photo(t, 2))
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			return
		}
		if err := os.Chmod(files, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(files, 0o700) })
		dirs, err := os.ReadDir(files)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range dirs {
			if err := os.Chmod(filepath.Join(files, d.Name()), 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(files, d.Name()), 0o700) })
		}
		result = mustDo(t, server, http.MethodPost, "/api/v1/tree/empty", `{"confirm":"empty tree"}`, http.StatusOK)
		if result["media_files_left"] != float64(2) {
			t.Errorf("result = %v, want the file and its thumbnail left", result)
		}
		if n := countPersons(t, server); n != 0 {
			t.Errorf("%d persons are left; a file that stays does not keep the tree", n)
		}
		_ = stores
	})
}

// TestEmptyTree_MediaBusy: an upload between its file and its event, or a
// backup being written, in this process or another, refuses Empty tree with
// nothing changed, and is not kept waiting by a refused one.
func TestEmptyTree_MediaBusy(t *testing.T) {
	shortMediaLockWait(t)
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		ctx := context.Background()
		cfg.MediaDir = t.TempDir()
		server, stores := serveMedia(t, cfg)
		_, other := serveMedia(t, cfg) // as a second process would open it
		ada := createPerson(t, server, "Ada", "Media")
		file := photo(t, 1)
		id := upload(t, server, ada, "", file)["id"].(string)
		assertBusy := func(label string) {
			t.Helper()
			called := false
			if _, err := stores.EmptyTree(ctx, func() error { called = true; return nil }); !errors.Is(err, repository.ErrTreeBusy) || called {
				t.Errorf("%s: EmptyTree = %v (before called: %v), want ErrTreeBusy before anything is removed", label, err, called)
			}
			if rec := mustDo(t, server, http.MethodPost, "/api/v1/tree/empty", `{"confirm":"empty tree"}`, http.StatusConflict); rec["code"] != "tree_busy" {
				t.Errorf("%s: POST /tree/empty = %v, want tree_busy", label, rec)
			}
			if servedMedia(t, server, id, "").content != string(file) {
				t.Errorf("%s: the refused empty changed the item", label)
			}
		}

		for label, holder := range map[string]*Stores{"this process": stores, "another process": other} {
			release, err := holder.MediaFiles().Hold(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// Uploads go on beside each other and beside a backup.
			second, err := holder.MediaFiles().Hold(ctx)
			if err != nil {
				t.Fatal(err)
			}
			second()
			second() // releasing twice releases once
			assertBusy("held by " + label)
			release()
		}

		// A backup holds it until its last file is written.
		for label, run := range map[string]func(io.Writer) error{
			"the server's backup":  func(w io.Writer) error { _, err := other.Backup(ctx, false, w, "test"); return err },
			"the command's backup": func(w io.Writer) error { _, err := Backup(ctx, cfg, w, "test"); return err },
		} {
			stalled := &stallingWriter{reached: make(chan struct{}), resume: make(chan struct{})}
			done := make(chan error, 1)
			go func() { done <- run(stalled) }()
			<-stalled.reached
			assertBusy(label)
			close(stalled.resume)
			if err := <-done; err != nil {
				t.Errorf("%s beside a refused empty: %v", label, err)
			}
		}

		// A holder waits for an empty under way, and gives up with its request.
		release, err := other.mediaLock.lockAll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		waiting, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if _, err := stores.MediaFiles().Hold(waiting); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Hold while the files are being deleted = %v, want it to wait", err)
		}
		if _, err := other.MediaFiles().Hold(waiting); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Hold in the same process = %v, want it to wait", err)
		}
		release()
		if _, err := stores.EmptyTree(ctx, noBefore); err != nil {
			t.Errorf("EmptyTree with nothing held: %v", err)
		}
	})
}

// stallingWriter blocks its first Write until resume is closed.
type stallingWriter struct {
	reached, resume chan struct{}
	stalled         bool
}

func (w *stallingWriter) Write(p []byte) (int, error) {
	if !w.stalled {
		w.stalled = true
		close(w.reached)
		<-w.resume
	}
	return len(p), nil
}

// TestEmptyTree_BeforeFails: a failure of what runs first empties nothing.
func TestEmptyTree_BeforeFails(t *testing.T) {
	cfg := mediaConfigs()[BackendSQLite](t)
	cfg.MediaDir = t.TempDir()
	server, stores := serveMedia(t, cfg)
	id := upload(t, server, createPerson(t, server, "Ada", "Media"), "", photo(t, 1))["id"].(string)
	boom := errors.New("boom")
	if _, err := stores.EmptyTree(context.Background(), func() error { return boom }); !errors.Is(err, boom) {
		t.Errorf("EmptyTree = %v, want boom", err)
	}
	servedMedia(t, server, id, "")
}

func TestMediaLock_Fails(t *testing.T) {
	boom := errors.New("boom")
	lock := &mediaLock{open: func(context.Context) (dbLock, error) { return nil, boom }}
	if _, err := lock.hold(context.Background()); !errors.Is(err, boom) {
		t.Errorf("hold = %v, want boom", err)
	}
	if _, err := lock.lockAll(context.Background()); !errors.Is(err, boom) {
		t.Errorf("lockAll = %v, want boom", err)
	}
	files := &MediaFiles{lock: lock}
	if _, err := files.Hold(context.Background()); !errors.Is(err, boom) {
		t.Errorf("Hold = %v, want boom", err)
	}
}

// TestBackup_Media backs up, checks and restores a tree with media files, from
// each backend into the other, and reports the files that are missing
// (ADR-020 §6).
func TestBackup_Media(t *testing.T) {
	configs := mediaConfigs()
	into := map[Backend]Backend{BackendSQLite: BackendPostgres, BackendPostgres: BackendSQLite}
	for from, to := range into {
		t.Run(string(from)+" to "+string(to), func(t *testing.T) {
			ctx := context.Background()
			cfg := configs[from](t)
			cfg.MediaDir = t.TempDir()
			server, stores := serveMedia(t, cfg)
			ada := createPerson(t, server, "Ada", "Media")
			kept, lost := photo(t, 1), photo(t, 2)
			keptID := upload(t, server, ada, "", kept)["id"].(string)
			lostID := upload(t, server, ada, "", lost)["id"].(string)
			before := servedMedia(t, server, keptID, "")
			if check := mustDo(t, server, http.MethodGet, "/api/v1/backup/check", "", http.StatusOK); check["missing_media_files"] != float64(0) {
				t.Errorf("check = %v, want none missing", check)
			}
			hash := mediafiles.Hash(lost)
			if err := os.Remove(filepath.Join(cfg.MediaDir, "files", hash[:2], hash)); err != nil {
				t.Fatal(err)
			}
			if check := mustDo(t, server, http.MethodGet, "/api/v1/backup/check", "", http.StatusOK); check["missing_media_files"] != float64(1) {
				t.Errorf("check = %v, want 1 missing", check)
			}

			archive := filepath.Join(t.TempDir(), "backup.zip")
			f, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			m, err := Backup(ctx, cfg, f, "test")
			if err := errors.Join(err, f.Close()); err != nil {
				t.Fatalf("Backup: %v", err)
			}
			if m.FormatVersion != 2 || m.Media.Files != 3 || m.MissingMediaFiles() != 1 {
				t.Errorf("manifest: format %d, media %+v; want format 2, 3 files and 1 missing", m.FormatVersion, m.Media)
			}
			if _, err := backup.VerifyFile(archive); err != nil {
				t.Errorf("VerifyFile: %v", err)
			}
			unset := *cfg
			unset.MediaDir = ""
			if _, err := Backup(ctx, &unset, io.Discard, "test"); !errors.Is(err, backup.ErrMediaUnavailable) || !strings.Contains(err.Error(), "MEDIA_DIR") {
				t.Errorf("Backup without MEDIA_DIR = %v, want a refusal naming it", err)
			}
			unset.MediaDir = filepath.Join(t.TempDir(), "nothing")
			if _, err := Backup(ctx, &unset, io.Discard, "test"); !errors.Is(err, backup.ErrMediaUnavailable) {
				t.Errorf("Backup with a missing MEDIA_DIR = %v, want ErrMediaUnavailable", err)
			}

			target := configs[to](t)
			for label, dir := range map[string]string{"unset": "", "not there": filepath.Join(t.TempDir(), "nothing")} {
				target.MediaDir = dir
				if _, err := Restore(ctx, target, archive); err == nil || !strings.Contains(err.Error(), "MEDIA_DIR") {
					t.Errorf("Restore with MEDIA_DIR %s = %v, want a refusal naming it", label, err)
				}
			}
			target.MediaDir = t.TempDir()
			result, err := Restore(ctx, target, archive)
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if result.MissingFiles != 1 {
				t.Errorf("Restore reports %d missing files, want 1", result.MissingFiles)
			}
			restored, _ := serveMedia(t, target)
			if servedMedia(t, restored, keptID, "") != before {
				t.Error("the restored item is served differently")
			}
			if rec := fetch(restored, "/api/v1/media/"+lostID+"/content"); rec.Code != http.StatusNotFound {
				t.Errorf("the lost item's content = %d, want 404", rec.Code)
			}

			// A database that holds a tree gets no files.
			other := configs[from](t)
			otherServer, otherStores := serveMedia(t, other)
			createPerson(t, otherServer, "Already", "There")
			if err := otherStores.Close(); err != nil {
				t.Fatal(err)
			}
			other.MediaDir = t.TempDir()
			if _, err := Restore(ctx, other, archive); !errors.Is(err, backup.ErrNotEmpty) {
				t.Errorf("Restore into a database with a tree = %v, want ErrNotEmpty", err)
			}
			if entries, err := os.ReadDir(other.MediaDir); err != nil || len(entries) != 0 {
				t.Errorf("the refused restore left %d entries in MEDIA_DIR, %v", len(entries), err)
			}
			_ = stores
		})
	}
}

// TestBackup_FormatOneRestoresWithMediaDirSet: an archive with no files needs
// no MEDIA_DIR and leaves one alone.
func TestBackup_FormatOneRestoresWithMediaDirSet(t *testing.T) {
	cfg := mediaConfigs()[BackendSQLite](t)
	cfg.MediaDir = t.TempDir()
	assertRestore(t, cfg)
	if entries, err := os.ReadDir(cfg.MediaDir); err != nil || len(entries) != 0 {
		t.Errorf("MEDIA_DIR holds %d entries, %v; want none", len(entries), err)
	}
}

// TestBackup_WithoutMedia: with the owner's setting off, the command's and the
// server's backups leave the files out and need no media directory, a full
// backup still carries them, and a restore of one without them counts what
// MEDIA_DIR lacks: every file, or none once they are put back (#2249).
func TestBackup_WithoutMedia(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		ctx := context.Background()
		inDatabase, err := openMedia(cfg)
		if err != nil {
			t.Fatal(err)
		}
		server := mediaServer(inDatabase)
		ada := createPerson(t, server, "Ada", "Media")
		oldFile, newFile := photo(t, 1), photo(t, 2)
		oldID := upload(t, server, ada, "", oldFile)["id"].(string)
		if err := inDatabase.Close(); err != nil {
			t.Fatal(err)
		}
		cfg.MediaDir = t.TempDir()
		server, stores := serveMedia(t, cfg)
		newID := upload(t, server, ada, "", newFile)["id"].(string)
		mustDo(t, server, http.MethodPut, "/api/v1/settings/backup", `{"include_media":false}`, http.StatusOK)

		archive := filepath.Join(t.TempDir(), "backup.zip")
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		commandManifest, err := Backup(ctx, cfg, f, "test")
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatalf("Backup: %v", err)
		}
		download := func(query string) *backup.Manifest {
			t.Helper()
			rec := fetch(server, "/api/v1/backup"+query)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /backup%s = %d %s", query, rec.Code, rec.Body)
			}
			m, err := backup.Verify(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
			if err != nil {
				t.Fatalf("GET /backup%s: %v", query, err)
			}
			return m
		}
		for label, m := range map[string]*backup.Manifest{"the command": commandManifest, "the download": download("")} {
			if m.Media == nil || *m.Media != (backup.MediaManifest{Missing: 2}) {
				t.Errorf("%s: media = %+v, want not included and 2 missing", label, m.Media)
			}
		}
		if m := download("?full=true"); m.Media == nil || *m.Media != (backup.MediaManifest{Included: true, Files: 2}) {
			t.Errorf("the full download: media = %+v, want 2 files", m.Media)
		}

		// Files that are not there concern a full backup only.
		files := filepath.Join(cfg.MediaDir, "files")
		aside := filepath.Join(cfg.MediaDir, "aside")
		if err := os.Rename(files, aside); err != nil {
			t.Fatal(err)
		}
		if check := mustDo(t, server, http.MethodGet, "/api/v1/backup/check", "", http.StatusOK); check["missing_media_files"] != float64(0) {
			t.Errorf("check = %v, want none missing", check)
		}
		if check := mustDo(t, server, http.MethodGet, "/api/v1/backup/check?full=true", "", http.StatusConflict); check["code"] != "backup_media_unavailable" {
			t.Errorf("full check = %v, want backup_media_unavailable", check)
		}
		if _, err := stores.Backup(ctx, false, io.Discard, "test"); err != nil {
			t.Errorf("Backup without files/ = %v, want it made", err)
		}
		unset := *cfg
		unset.MediaDir = ""
		if _, err := Backup(ctx, &unset, io.Discard, "test"); err != nil {
			t.Errorf("Backup without MEDIA_DIR = %v, want it made", err)
		}
		if err := os.Rename(aside, files); err != nil {
			t.Fatal(err)
		}

		restoreInto := func(dir string) (RestoreResult, *api.Server) {
			t.Helper()
			target := mediaConfigs()[stores.Backend](t)
			target.MediaDir = dir
			result, err := Restore(ctx, target, archive)
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			restored, restoredStores := serveMedia(t, target)
			if include, err := restoredStores.Settings.BackupIncludesMedia(ctx); err != nil || include {
				t.Errorf("the restored setting = %v, %v; want off", include, err)
			}
			if servedMedia(t, restored, oldID, "").content != string(oldFile) {
				t.Error("the upload held in the database is not restored")
			}
			return result, restored
		}
		result, restored := restoreInto(t.TempDir())
		if result.MissingFiles != 2 {
			t.Errorf("Restore reports %d missing files, want 2", result.MissingFiles)
		}
		list := mustDo(t, restored, http.MethodGet, "/api/v1/persons/"+ada+"/media", "", http.StatusOK)
		if items, _ := list["items"].([]any); len(items) != 2 {
			t.Errorf("the restored person's media = %v, want both items", list)
		}
		if rec := fetch(restored, "/api/v1/media/"+newID+"/content"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"file_missing"`) {
			t.Errorf("content = %d %s, want 404 file_missing", rec.Code, rec.Body)
		}
		if rec := fetch(restored, "/api/v1/media/"+newID+"/thumbnail"); rec.Code != http.StatusNotFound {
			t.Errorf("thumbnail = %d %s, want 404", rec.Code, rec.Body)
		}

		// The media directory's own backup, put in place first.
		copied := t.TempDir()
		if err := os.CopyFS(copied, os.DirFS(cfg.MediaDir)); err != nil {
			t.Fatal(err)
		}
		result, restored = restoreInto(copied)
		if result.MissingFiles != 0 {
			t.Errorf("Restore beside the files reports %d missing, want none", result.MissingFiles)
		}
		if servedMedia(t, restored, newID, "").content != string(newFile) {
			t.Error("the upload put back in MEDIA_DIR is not served")
		}
	})
}
