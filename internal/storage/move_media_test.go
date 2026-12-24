package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
)

// databaseMedia is a tree whose files are all in the database, as a release
// before MEDIA_DIR left it.
type databaseMedia struct {
	served map[string]served // what the server answered, by "id?query"
	events int               // events that hold bytes
}

// newDatabaseMedia fills cfg's database, without MEDIA_DIR, with an upload, a
// file attached to an imported reference, one handed on within a media group,
// a deleted item, and uploads on a merged, a closed and an open branch. One
// event carries a field this release does not know, and one an author.
func newDatabaseMedia(t *testing.T, cfg *config.Config) databaseMedia {
	t.Helper()
	server, stores := serveMedia(t, cfg)
	ada, grace := createPerson(t, server, "Ada", "Media"), createPerson(t, server, "Grace", "Media")
	keys := map[string]string{} // query by item

	first := upload(t, server, ada, "", photo(t, 1))["id"].(string)
	keys[first] = ""

	reference := importedReference(t, stores, ada)
	if rec := sendFile(t, server, http.MethodPut, "/api/v1/media/"+reference+"/content", photo(t, 2)); rec.Code != http.StatusOK {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	keys[reference] = ""

	remove := func(id any) {
		now := mustDo(t, server, http.MethodGet, fmt.Sprintf("/api/v1/media/%v", id), "", http.StatusOK)
		mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/media/%v?version=%v", id, now["version"]), "", http.StatusNoContent)
	}
	holder := upload(t, server, ada, "", photo(t, 3))["id"]
	heir := mustDo(t, server, http.MethodPost, fmt.Sprintf("/api/v1/media/%v/links", holder),
		fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, grace), http.StatusCreated)["id"].(string)
	remove(holder)
	keys[heir] = ""
	remove(upload(t, server, ada, "", photo(t, 4))["id"])

	for shade, name := range []string{"merged", "closed", "open"} {
		branch := mustDo(t, server, http.MethodPost, "/api/v1/branches", fmt.Sprintf(`{"name":%q}`, name), http.StatusCreated)["id"].(string)
		item := upload(t, server, ada, "?branch="+branch, photo(t, uint8(10+shade)))["id"].(string)
		switch name {
		case "merged":
			mustDo(t, server, http.MethodPost, "/api/v1/branches/"+branch+"/merge", "{}", http.StatusOK)
			keys[item] = ""
		case "closed":
			mustDo(t, server, http.MethodDelete, "/api/v1/branches/"+branch, "", http.StatusNoContent)
		case "open":
			keys[item] = "?branch=" + branch
		}
	}

	stream := " WHERE stream_id = '" + first + "'"
	var data string
	if err := stores.db.QueryRow(`SELECT data FROM events` + stream).Scan(&data); err != nil {
		t.Fatal(err)
	}
	data = strings.TrimSuffix(data, "}") + `, "from_the_future": {"b": 1.50, "a": "<\u00e9> & 12345678901234567890"}}`
	metadata := `{"user_id": "` + uuid.NewString() + `"}`
	if _, err := stores.db.Exec(`UPDATE events SET data = '` + data + `', metadata = '` + metadata + `'` + stream); err != nil {
		t.Fatal(err)
	}

	before := databaseMedia{served: servedItems(t, server, keys)}
	for _, e := range loggedEvents(t, stores) {
		if holdsBytes(e) {
			before.events++
		}
	}
	// Eight with a file and one more replayed by the merge.
	if before.events != 9 {
		t.Fatalf("%d events hold bytes, want 9", before.events)
	}
	if err := stores.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.MediaDir = initializedMediaDir(t)
	return before
}

// initializedMediaDir returns a media directory a server has used.
func initializedMediaDir(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	dir, err := mediafiles.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Init(); err != nil {
		t.Fatal(err)
	}
	return path
}

func servedItems(t *testing.T, server *api.Server, queries map[string]string) map[string]served {
	t.Helper()
	out := map[string]served{}
	for id, query := range queries {
		out[id+query] = servedMedia(t, server, id, query)
	}
	return out
}

// assertServed starts a server on cfg and expects it to serve every item as
// before.
func (m databaseMedia) assertServed(t *testing.T, cfg *config.Config, label string) {
	t.Helper()
	server, stores := serveMedia(t, cfg)
	defer func() { _ = stores.Close() }()
	queries := map[string]string{}
	for key := range m.served {
		id, query, found := strings.Cut(key, "?")
		if found {
			query = "?" + query
		}
		queries[id] = query
	}
	if got := servedItems(t, server, queries); !maps.Equal(got, m.served) {
		t.Errorf("%s: an item is served differently than before the move", label)
	}
}

// loggedEvent is an event as the table holds it: its data by member, each as it
// is written, and every other column as one text.
type loggedEvent struct {
	columns string
	data    map[string]json.RawMessage
}

func loggedEvents(t *testing.T, stores *Stores) []loggedEvent {
	t.Helper()
	rows, err := stores.db.Query(`SELECT id, stream_id, stream_type, branch_id, version, event_type,
		CAST(metadata AS TEXT), CAST(timestamp AS TEXT), position, data FROM events ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []loggedEvent
	for rows.Next() {
		columns := make([]any, 9)
		dest := make([]any, 0, 10)
		for i := range columns {
			dest = append(dest, &columns[i])
		}
		var data []byte
		if err := rows.Scan(append(dest, &data)...); err != nil {
			t.Fatal(err)
		}
		for i, c := range columns {
			if b, ok := c.([]byte); ok {
				columns[i] = string(b)
			}
		}
		e := loggedEvent{columns: fmt.Sprint(columns...)}
		if err := json.Unmarshal(data, &e.data); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func holdsBytes(e loggedEvent) bool {
	return strings.HasPrefix(string(e.data["file_data"]), `"`) || strings.HasPrefix(string(e.data["thumbnail_data"]), `"`)
}

// assertOnlyBytesReplaced expects after to be before with the bytes of every
// event replaced by their hash, and nothing else changed.
func assertOnlyBytesReplaced(t *testing.T, before, after []loggedEvent) {
	t.Helper()
	if len(after) != len(before) {
		t.Fatalf("the log holds %d events, want the %d of before", len(after), len(before))
	}
	for i, want := range before {
		for _, field := range []string{"file_data", "thumbnail_data"} {
			var content []byte
			if err := json.Unmarshal(orNull(want.data[field]), &content); err != nil {
				t.Fatal(err)
			}
			if len(content) > 0 {
				delete(want.data, field)
				want.data[hashFieldOf[field]] = json.RawMessage(`"` + mediafiles.Hash(content) + `"`)
			}
		}
		if after[i].columns != want.columns {
			t.Errorf("event %d is now %s, want %s", i, after[i].columns, want.columns)
		}
		if !maps.EqualFunc(after[i].data, want.data, func(a, b json.RawMessage) bool { return string(a) == string(b) }) {
			t.Errorf("the data of event %d (%s) changed beyond its bytes", i, want.columns)
		}
	}
}

func orNull(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return json.RawMessage("null")
	}
	return raw
}

// readLog returns the log of cfg's database, with every other user stopped.
func readLog(t *testing.T, cfg *config.Config) []loggedEvent {
	t.Helper()
	stores, err := Open(cfg, AccessRebuild)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	return loggedEvents(t, stores)
}

// assertMoved expects no event and no media row to hold bytes, and every hash
// to name a file.
func assertMoved(t *testing.T, cfg *config.Config) {
	t.Helper()
	stores, err := openMedia(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	// The upload, the attached file, the heir's, and the merged and the open
	// branch's.
	assertStored(t, stores, cfg.MediaDir, 5)
	warning := stores.ProjectionFailureWarning(context.Background())
	if warning != "" {
		t.Errorf("serve warns %q", warning)
	}
}

// TestMoveMedia moves every file out of the database, on every branch, and
// changes nothing else in the log; items are served as before, after another
// rebuild too (ADR-020 §4).
func TestMoveMedia(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		ctx := context.Background()
		before := newDatabaseMedia(t, cfg)
		log := readLog(t, cfg)

		var progress []int
		result, err := MoveMedia(ctx, cfg, func(done, total int) {
			if total != before.events {
				t.Errorf("progress of %d events, want %d", total, before.events)
			}
			progress = append(progress, done)
		})
		if err != nil {
			t.Fatalf("MoveMedia: %v", err)
		}
		if result.Events != before.events || !result.Rebuilt || result.VacuumErr != nil || result.Target == "" {
			t.Errorf("result = %+v, want %d events, rebuilt and no warning", result, before.events)
		}
		if len(progress) != before.events || progress[len(progress)-1] != before.events {
			t.Errorf("progress = %v, want 1 to %d", progress, before.events)
		}
		assertMoved(t, cfg)
		assertOnlyBytesReplaced(t, log, readLog(t, cfg))
		before.assertServed(t, cfg, "after the move")

		stores, err := Open(cfg, AccessRebuild)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stores.RebuildReadModel(ctx); err != nil {
			t.Fatalf("rebuild: %v", err)
		}
		if err := stores.Close(); err != nil {
			t.Fatal(err)
		}
		assertMoved(t, cfg)
		before.assertServed(t, cfg, "after another rebuild")

		again, err := MoveMedia(ctx, cfg, nil)
		if err != nil || again.Events != 0 || again.Rebuilt {
			t.Errorf("a second move = %+v, %v; want nothing to do", again, err)
		}
	})
}

// TestMoveMedia_ShrinksSQLite: the command gives the freed space back, also
// when an event does not replay, which fails the rebuild on every run.
func TestMoveMedia_ShrinksSQLite(t *testing.T) {
	t.Run("moved", func(t *testing.T) {
		testShrinksSQLite(t, func(t *testing.T, cfg *config.Config) {
			if result, err := MoveMedia(context.Background(), cfg, nil); err != nil || result.VacuumErr != nil {
				t.Fatalf("MoveMedia = %+v, %v", result, err)
			}
		})
	})
	t.Run("rebuild failed", func(t *testing.T) {
		testShrinksSQLite(t, func(t *testing.T, cfg *config.Config) {
			stores, err := Open(cfg, AccessRebuild)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stores.Close() }()
			if err := stores.OpenMediaDir(context.Background(), cfg); err != nil {
				t.Fatal(err)
			}
			stores.ReadModel = refusesPersons{stores.ReadModel}
			result := MoveMediaResult{}
			if err := stores.moveMedia(context.Background(), stores.media, nil, &result); !errors.Is(err, errRefused) || result.Rebuilt {
				t.Fatalf("moveMedia = %+v, %v; want the rebuild to fail", result, err)
			}
		})
	})
}

var errRefused = errors.New("refused")

// refusesPersons is a read model a person's events do not project into.
type refusesPersons struct{ repository.ReadModelStore }

func (refusesPersons) SavePerson(context.Context, domain.BranchID, *repository.PersonReadModel) error {
	return errRefused
}

func testShrinksSQLite(t *testing.T, move func(t *testing.T, cfg *config.Config)) {
	t.Helper()
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}
	server, stores := serveMedia(t, cfg)
	const size = 4 << 20
	file := append([]byte("%PDF-1.4\n"), make([]byte, size)...)
	upload(t, server, createPerson(t, server, "Ada", "Media"), "", file)
	if err := stores.Close(); err != nil {
		t.Fatal(err)
	}
	fileSize := func() int64 {
		info, err := os.Stat(cfg.SQLitePath)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	if before := fileSize(); before < 2*size {
		t.Fatalf("the database is %d bytes, want both copies in it", before)
	}
	cfg.MediaDir = initializedMediaDir(t)
	move(t, cfg)
	if after := fileSize(); after > size/2 {
		t.Errorf("the database is still %d bytes", after)
	}
}

// TestMoveMedia_Interrupted stops the move part way through the events, then
// during the closing rebuild. Neither loses anything, and running it again
// finishes the job.
func TestMoveMedia_Interrupted(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		before := newDatabaseMedia(t, cfg)
		log := readLog(t, cfg)

		ctx, cancel := context.WithCancel(context.Background())
		result, err := MoveMedia(ctx, cfg, func(done, _ int) {
			if done == 2 {
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) || result.Events != 2 {
			t.Fatalf("interrupted move = %+v, %v; want it canceled after 2 events", result, err)
		}
		before.assertServed(t, cfg, "after an interrupted move")

		// Every event is moved, and the rebuild stops once it has emptied the
		// read model.
		stores, err := Open(cfg, AccessRebuild)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel = context.WithCancel(context.Background())
		defer cancel()
		if err := stores.OpenMediaDir(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		stores.ReadModel = stopAfterReset{stores.ReadModel, cancel}
		result = MoveMediaResult{}
		err = stores.moveMedia(ctx, stores.media, nil, &result)
		if !errors.Is(err, context.Canceled) || result.Events != before.events-2 || result.Rebuilt {
			t.Fatalf("interrupted rebuild = %+v, %v; want it canceled after the other events", result, err)
		}
		if err := stores.Close(); err != nil {
			t.Fatal(err)
		}
		assertOnlyBytesReplaced(t, log, readLog(t, cfg))

		result, err = MoveMedia(context.Background(), cfg, nil)
		if err != nil || result.Events != 0 || !result.Rebuilt {
			t.Fatalf("the rerun = %+v, %v; want only the rebuild", result, err)
		}
		assertMoved(t, cfg)
		before.assertServed(t, cfg, "after the rerun")
	})
}

// stopAfterReset is a read model whose rebuild is interrupted as it starts to
// replay the log.
type stopAfterReset struct {
	repository.ReadModelStore
	stop context.CancelFunc
}

func (s stopAfterReset) SetSchemaVersion(ctx context.Context, version int) error {
	defer s.stop()
	return s.ReadModelStore.SetSchemaVersion(ctx, version)
}

// TestMoveMedia_BeforeTheRebuild: a move stopped between the last event and the
// rebuild is finished by the next run, and served meanwhile.
func TestMoveMedia_BeforeTheRebuild(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		before := newDatabaseMedia(t, cfg)
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := MoveMedia(ctx, cfg, func(done, total int) {
			if done == total {
				cancel()
			}
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("MoveMedia = %v, want it canceled", err)
		}
		before.assertServed(t, cfg, "before the rebuild")
		result, err := MoveMedia(context.Background(), cfg, nil)
		if err != nil || result.Events != 0 || !result.Rebuilt {
			t.Fatalf("the rerun = %+v, %v; want only the rebuild", result, err)
		}
		assertMoved(t, cfg)
		before.assertServed(t, cfg, "after the rerun")
	})
}

// TestMoveMedia_FailedWrite: a file that cannot be written stops the move with
// its event untouched, and once it can be, running it again finishes.
func TestMoveMedia_FailedWrite(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		before := newDatabaseMedia(t, cfg)
		log := readLog(t, cfg)
		// A directory where the second upload's file goes.
		hash := mediafiles.Hash(photo(t, 2))
		inTheWay := filepath.Join(cfg.MediaDir, "files", hash[:2], hash, "in-the-way")
		if err := os.MkdirAll(inTheWay, 0o700); err != nil {
			t.Fatal(err)
		}
		result, err := MoveMedia(context.Background(), cfg, nil)
		if err == nil || !strings.Contains(err.Error(), "store media file") || result.Events != 1 {
			t.Fatalf("MoveMedia = %+v, %v; want a failed write after 1 event", result, err)
		}
		untouched := 0
		for i, e := range readLog(t, cfg) {
			if holdsBytes(e) {
				untouched++
				if string(e.data["file_data"]) != string(log[i].data["file_data"]) {
					t.Errorf("event %d holds other bytes", i)
				}
			}
		}
		if untouched != before.events-1 {
			t.Errorf("%d events hold bytes, want %d", untouched, before.events-1)
		}
		before.assertServed(t, cfg, "after a failed write")

		if err := os.RemoveAll(filepath.Dir(inTheWay)); err != nil {
			t.Fatal(err)
		}
		if _, err := MoveMedia(context.Background(), cfg, nil); err != nil {
			t.Fatalf("the rerun: %v", err)
		}
		assertMoved(t, cfg)
		assertOnlyBytesReplaced(t, log, readLog(t, cfg))
		before.assertServed(t, cfg, "after the rerun")
	})
}

// damagingStore is a media directory whose disk damages what it stores.
type damagingStore struct{ *mediafiles.Dir }

func (damagingStore) GetVerified(string) ([]byte, error) { return nil, mediafiles.ErrMissing }

// TestMoveEventFiles_ReadBackFails: an event keeps its bytes unless its file
// reads back whole.
func TestMoveEventFiles_ReadBackFails(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		newDatabaseMedia(t, cfg)
		stores, err := openMedia(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stores.Close() }()
		log := loggedEvents(t, stores)
		moved := 0
		err = stores.moveEventFiles(context.Background(), damagingStore{stores.media}, nil, &moved)
		if !errors.Is(err, mediafiles.ErrMissing) || moved != 0 {
			t.Fatalf("moveEventFiles = %d, %v; want the read-back to fail", moved, err)
		}
		for i, e := range loggedEvents(t, stores) {
			if !maps.EqualFunc(e.data, log[i].data, func(a, b json.RawMessage) bool { return string(a) == string(b) }) {
				t.Errorf("event %d changed", i)
			}
		}
	})
}

// TestMoveEventFiles_UnknownEventType: events are found by their fields, so one
// of a type this release does not know is moved too.
func TestMoveEventFiles_UnknownEventType(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		cfg.MediaDir = t.TempDir()
		stores, err := openMedia(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stores.Close() }()
		ctx := context.Background()
		m := domain.NewMedia("Future", "person", uuid.New())
		m.FileData = []byte("content")
		m.FileSize = int64(len(m.FileData))
		if err := stores.Events.Append(ctx, m.ID, "media", []domain.Event{domain.NewMediaCreated(m)}, -1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
		if _, err := stores.db.Exec(`UPDATE events SET event_type = 'FromTheFuture'`); err != nil {
			t.Fatal(err)
		}
		log := loggedEvents(t, stores)
		moved := 0
		if err := stores.moveEventFiles(ctx, stores.media, nil, &moved); err != nil || moved != 1 {
			t.Fatalf("moveEventFiles = %d, %v; want 1 event", moved, err)
		}
		assertOnlyBytesReplaced(t, log, loggedEvents(t, stores))
	})
}

// TestMoveMedia_Refusals: it needs MEDIA_DIR and the database to itself.
func TestMoveMedia_Refusals(t *testing.T) {
	ctx := context.Background()
	if _, err := MoveMedia(ctx, &config.Config{DemoMode: true, MediaDir: t.TempDir()}, nil); !errors.Is(err, ErrMoveMediaMemory) {
		t.Errorf("in demo mode: %v, want ErrMoveMediaMemory", err)
	}
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		if _, err := MoveMedia(ctx, cfg, nil); !errors.Is(err, ErrMoveMediaNoDir) {
			t.Errorf("without MEDIA_DIR: %v, want ErrMoveMediaNoDir", err)
		}
		cfg.MediaDir = filepath.Join(t.TempDir(), "nothing")
		if _, err := MoveMedia(ctx, cfg, nil); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("with a missing MEDIA_DIR: %v, want ErrNotExist", err)
		}
		cfg.MediaDir = t.TempDir()
		if _, err := MoveMedia(ctx, cfg, nil); !errors.Is(err, mediafiles.ErrNoFilesDir) {
			t.Errorf("with a MEDIA_DIR no server has used: %v, want ErrNoFilesDir", err)
		}
		cfg.MediaDir = initializedMediaDir(t)
		for access, want := range map[Access]error{AccessServe: ErrServerRunning, AccessRebuild: ErrRebuildRunning} {
			stores, err := Open(cfg, access)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := MoveMedia(ctx, cfg, nil); !errors.Is(err, want) {
				t.Errorf("while the database is held: %v, want %v", err, want)
			}
			if err := stores.Close(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestMoveMedia_UnmovableEvent: an event that contradicts its bytes stops the
// move unchanged, and the error names the item and suggests no useless rerun.
func TestMoveMedia_UnmovableEvent(t *testing.T) {
	eachMediaBackend(t, func(t *testing.T, cfg *config.Config) {
		cfg.MediaDir = initializedMediaDir(t)
		stores, err := openMedia(cfg)
		if err != nil {
			t.Fatal(err)
		}
		m := domain.NewMedia("Odd", "person", uuid.New())
		m.FileData, m.FileSize = []byte("content"), 8
		err = stores.Events.Append(context.Background(), m.ID, "media", []domain.Event{domain.NewMediaCreated(m)}, -1, repository.MainScope)
		if err := errors.Join(err, stores.Close()); err != nil {
			t.Fatal(err)
		}
		_, err = MoveMedia(context.Background(), cfg, nil)
		if !errors.Is(err, errUnmovable) || !strings.Contains(err.Error(), m.ID.String()) || strings.Contains(err.Error(), "again to finish") {
			t.Errorf("MoveMedia = %v, want it to name item %s and not suggest a rerun", err, m.ID)
		}
		if !holdsBytes(readLog(t, cfg)[0]) {
			t.Error("the event lost its bytes")
		}
	})
}

func TestReplaceFileBytes(t *testing.T) {
	const a, b = `"Y29udGVudA=="`, `"dGh1bWI="` // "content" and "thumb"
	hash := func(content string) string { return `"` + mediafiles.Hash([]byte(content)) + `"` }
	contentHash, thumbnailHash := `"content_hash":`+hash("content"), `"thumbnail_hash":`+hash("thumb")
	tests := []struct {
		name, data, want string
		wantErr          string
	}{
		{name: "both", data: `{"file_size":7,"file_data":` + a + `,"thumbnail_data":` + b + `,"title":"T"}`,
			want: `{"file_size":7,` + contentHash + `,` + thumbnailHash + `,"title":"T"}`},
		{name: "file first, spaced", data: ` { "file_data" : ` + a + ` , "n" : 1.50, "o":{"file_data":"x", "z" : [1, 2]} }`,
			want: `{` + contentHash + `,"n" : 1.50,"o":{"file_data":"x", "z" : [1, 2]}}`},
		{name: "thumbnail only", data: `{"file_data":null,"file_size":9,"thumbnail_data":` + b + `}`,
			want: `{"file_data":null,"file_size":9,` + thumbnailHash + `}`},
		{name: "empty file", data: `{"file_data":"","thumbnail_data":` + b + `}`,
			want: `{"file_data":"",` + thumbnailHash + `}`},
		{name: "empty hash field", data: `{"content_hash":"","file_data":` + a + `}`, want: `{` + contentHash + `}`},
		{name: "same hash", data: `{"file_data":` + a + `,` + contentHash + `}`, want: `{` + contentHash + `}`},
		{name: "another hash", data: `{"file_data":` + a + `,"content_hash":"ab"}`, wantErr: "not theirs"},
		{name: "another size", data: `{"file_data":` + a + `,"file_size":8}`, wantErr: "records a size of 8"},
		{name: "bad base64", data: `{"file_data":"?"}`, wantErr: "decode file_data"},
		{name: "bad size", data: `{"file_data":` + a + `,"file_size":"x"}`, wantErr: "decode file_size"},
		{name: "bad hash", data: `{"file_data":` + a + `,"content_hash":1}`, wantErr: "decode content_hash"},
		{name: "array", data: `[]`, wantErr: "not a JSON object"},
		{name: "empty", data: ``, wantErr: "EOF"},
		{name: "cut short", data: `{"a":1`, wantErr: "decode"},
		{name: "cut short in a value", data: `{"a":`, wantErr: "decode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := replaceFileBytes([]byte(tt.data), func(content []byte) (string, error) { return mediafiles.Hash(content), nil })
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || string(got) != tt.want {
				t.Errorf("got  %s, %v\nwant %s", got, err, tt.want)
			}
		})
	}
}
