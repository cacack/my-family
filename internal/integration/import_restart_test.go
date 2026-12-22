package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// An import that committed before the server that ran it stopped, so before
// it saved its report, is reported completed by the next server, not
// interrupted; a report left running whose import committed nothing is still
// reported interrupted (#2197). Each server opens the database afresh, as a
// restart does.

// importRestartBackends are the SQL backends the restart runs on, by the
// config that opens each one's database.
var importRestartBackends = []struct {
	name   string
	config func(t *testing.T) *config.Config
}{
	{"SQLite", func(t *testing.T) *config.Config {
		return &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}
	}},
	{"Postgres", func(t *testing.T) *config.Config { return &config.Config{DatabaseURL: pgtest.NewDatabase(t)} }},
}

// importServer is a server over st wired for imports as
// cmd/myfamily/main.go wires it: reports in st.Imports, and each import in one
// transaction of st.Transactor.
func importServer(st *storage.Stores) *api.Server {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	return api.NewServer(cfg, st.Events, st.ReadModel, st.Snapshots, nil,
		api.WithImportStore(st.Imports), api.WithTreeTransactor(st.Transactor))
}

// stopServer shuts server down and closes st, as a server stopping does.
func stopServer(t *testing.T, server *api.Server, st *storage.Stores) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	closeStores(t, st)
}

// importJob is the part of an import's report the test reads.
type importJob struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Result *struct {
		PersonsImported  int `json:"persons_imported"`
		FamiliesImported int `json:"families_imported"`
	} `json:"result"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func getImportJob(t *testing.T, server *api.Server, path string) importJob {
	t.Helper()
	rec := do(t, server, http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
	}
	var job importJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return job
}

// runImportJob imports the scenario's file as an import job and waits until
// it ends.
func runImportJob(t *testing.T, server *api.Server) importJob {
	t.Helper()
	file, err := os.ReadFile(emptyTreeGedcom)
	if err != nil {
		t.Fatal(err)
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "555SAMPLE.GED")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(file)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/imports", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start import: %d %s", rec.Code, rec.Body)
	}
	var started importJob
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		job := getImportJob(t, server, "/api/v1/gedcom/imports/"+started.ID)
		if job.State != "running" {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("import %s still running", job.ID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// leaveRunning saves the report of import id as it is saved when the import
// starts, which is what a server that stops before the import's end leaves.
func leaveRunning(t *testing.T, imports repository.ImportStore, id uuid.UUID, filename string, startedAt time.Time) {
	t.Helper()
	report, _ := json.Marshal(map[string]any{"id": id, "state": "running", "filename": filename, "started_at": startedAt})
	if err := imports.SaveImport(context.Background(), id, startedAt, report); err != nil {
		t.Fatalf("save running report: %v", err)
	}
}

func TestImport_CommittedBeforeReportSavedIsCompletedAfterRestart(t *testing.T) {
	for _, b := range importRestartBackends {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			cfg := b.config(t)

			// The import commits; its end is then unsaved, as when the server
			// stops between the commit and the report's save.
			st := openStores(t, cfg, storage.AccessServe)
			server := importServer(st)
			done := runImportJob(t, server)
			if done.State != "completed" || done.Result == nil {
				t.Fatalf("import %s: %+v", done.State, done.Error)
			}
			startedAt := time.Now().UTC().Truncate(time.Millisecond)
			leaveRunning(t, st.Imports, uuid.MustParse(done.ID), "555SAMPLE.GED", startedAt)
			stopServer(t, server, st)

			st = openStores(t, cfg, storage.AccessServe)
			server = importServer(st)
			job := getImportJob(t, server, "/api/v1/gedcom/imports/latest")
			if job.ID != done.ID || job.State != "completed" || job.Error != nil || job.Result == nil ||
				*job.Result != *done.Result {
				t.Errorf("after a restart, the committed import = %+v; want it completed with %+v", job, *done.Result)
			}
			persons, err := repository.ListAll(ctx, 1000, st.ReadModel.ListPersons)
			if err != nil || len(persons) != done.Result.PersonsImported {
				t.Errorf("the tree holds %d persons (%v); want the import's %d", len(persons), err, done.Result.PersonsImported)
			}

			// The contrast: a report left running whose import committed
			// nothing, started after the one above.
			lost := uuid.New()
			leaveRunning(t, st.Imports, lost, "lost.ged", startedAt.Add(time.Minute))
			stopServer(t, server, st)

			st = openStores(t, cfg, storage.AccessServe)
			server = importServer(st)
			defer stopServer(t, server, st)
			job = getImportJob(t, server, "/api/v1/gedcom/imports/latest")
			if job.ID != lost.String() || job.State != "failed" || job.Error == nil || job.Error.Code != "import_incomplete" {
				t.Errorf("after a restart, the uncommitted import = %+v; want it failed, import_incomplete", job)
			}
		})
	}
}
