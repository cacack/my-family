package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// loggedGedcom is a file whose import warns about a note it did not keep,
// quoting the note's text.
const loggedGedcom = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
	"0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 DATE 1 JAN 1880\n2 SOUR Family bible\n3 NOTE Secret citation note\n" +
	"0 @I2@ INDI\n1 NAME Mary /Example/\n" +
	"0 TRLR\n"

// stoppingEventStore stops the server's imports at its first append, which
// it lets through, as a shutdown arriving mid-import does.
type stoppingEventStore struct {
	*memory.EventStore
	once sync.Once
	stop func()
}

func (s *stoppingEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string,
	events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	s.once.Do(s.stop)
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func (s *stoppingEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	s.once.Do(s.stop)
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// explodingEventStore panics on every append, as a bug in the import would.
type explodingEventStore struct{ *memory.EventStore }

func (s explodingEventStore) Append(context.Context, uuid.UUID, string, []domain.Event, int64, repository.AppendScope) error {
	panic("append exploded")
}

func (s explodingEventStore) AppendStreams(context.Context, []repository.StreamAppend, ...repository.AppendOption) error {
	panic("append exploded")
}

// loggedImport imports file as name through POST /gedcom/import on a server
// over events, and returns the response's status and what the import logged.
func loggedImport(t *testing.T, events repository.EventStore, base *memory.EventStore, name, file string) (int, string) {
	t.Helper()
	server := NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events,
		memory.NewReadModelStore(), memory.NewSnapshotStore(base), nil, WithImportStore(memory.NewImportStore()))
	if stopping, ok := events.(*stoppingEventStore); ok {
		stopping.stop = server.imports.stop
	}
	var logged bytes.Buffer
	server.imports.log = slog.New(slog.NewTextHandler(&logged, nil))

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, file); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	// The response is sent once the import ended and logged it.
	server.Echo().ServeHTTP(rec, req)
	return rec.Code, logged.String()
}

// logLines returns the lines of logged whose message is msg.
func logLines(logged, msg string) []string {
	var lines []string
	for _, line := range strings.Split(logged, "\n") {
		if strings.Contains(line, `msg="`+msg+`"`) {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestImportLog_Completed: a completed import logs when it starts storing and
// when it ends, under one import ID, and each warning by the xrefs it names,
// leaving out the text it quotes (#2122).
func TestImportLog_Completed(t *testing.T) {
	events := memory.NewEventStore()
	status, logged := loggedImport(t, events, events, "family.ged", loggedGedcom)
	if status != http.StatusOK {
		t.Fatalf("import = %d, want 200:\n%s", status, logged)
	}

	storing := logLines(logged, "GEDCOM import storing")
	ended := logLines(logged, "GEDCOM import ended")
	if len(storing) != 1 || len(ended) != 1 {
		t.Fatalf("want one storing and one ended line, got:\n%s", logged)
	}
	_, afterID, _ := strings.Cut(storing[0], "import=")
	id := "import=" + strings.Fields(afterID)[0]
	for _, want := range []string{id, "file=family.ged", "size=" + strconv.Itoa(len(loggedGedcom)), "gedcom_version=5.5.1", "client_ip=192.0.2.1", "by="} {
		if !strings.Contains(storing[0], want) {
			t.Errorf("storing line has no %s: %s", want, storing[0])
		}
	}
	for _, want := range []string{id, "outcome=completed", "duration=", "persons=2", "families=0", "warnings=", "errors=0"} {
		if !strings.Contains(ended[0], want) {
			t.Errorf("ended line has no %s: %s", want, ended[0])
		}
	}

	warnings := logLines(logged, "GEDCOM import warning")
	if len(warnings) == 0 || !strings.Contains(ended[0], "warnings="+strconv.Itoa(len(warnings))) {
		t.Fatalf("want each warning the ended line counts logged, got:\n%s", logged)
	}
	if !slices.ContainsFunc(warnings, func(l string) bool { return strings.Contains(l, id) && strings.Contains(l, "xrefs=[@I1@]") }) {
		t.Errorf("no warning names @I1@:\n%s", logged)
	}
	for _, text := range []string{"Secret citation note", "Ann", "Example", "1880"} {
		if strings.Contains(logged, text) {
			t.Errorf("the log quotes %q from the file:\n%s", text, logged)
		}
	}
}

// TestImportLog_Cancelled: an import stopped partway logs that it did not
// complete, and how far it got (#2122, #2119).
func TestImportLog_Cancelled(t *testing.T) {
	events := &stoppingEventStore{EventStore: memory.NewEventStore()}
	status, logged := loggedImport(t, events, events.EventStore, "family.ged", loggedGedcom)
	if status != http.StatusInternalServerError {
		t.Fatalf("stopped import = %d, want 500:\n%s", status, logged)
	}
	ended := logLines(logged, "GEDCOM import ended")
	if len(ended) != 1 {
		t.Fatalf("want one ended line, got:\n%s", logged)
	}
	// It stopped before its second record, the first person stored.
	for _, want := range []string{"level=WARN", "outcome=incomplete", "phase=storing", "done=0", "total=2", "1 persons"} {
		if !strings.Contains(ended[0], want) {
			t.Errorf("ended line has no %s: %s", want, ended[0])
		}
	}
	if len(logLines(logged, "GEDCOM import warning")) != 0 {
		t.Errorf("a stopped import logged warnings of a result it has not:\n%s", logged)
	}
}

// TestImportLog_Panicked: an import that panics logs that it did not
// complete, without the panic's value, which can quote the file.
func TestImportLog_Panicked(t *testing.T) {
	events := explodingEventStore{memory.NewEventStore()}
	_, logged := loggedImport(t, events, events.EventStore, "family.ged", loggedGedcom)
	ended := logLines(logged, "GEDCOM import ended")
	if len(ended) != 1 || !strings.Contains(ended[0], "outcome=incomplete") ||
		strings.Contains(ended[0], "error=") || strings.Contains(ended[0], "append exploded") {
		t.Errorf("want one ended line, incomplete, with no panic text, got:\n%s", logged)
	}
}

// TestImportLog_Refused: a file the import refuses logs that it failed, but
// not why, as the reason can quote the file.
func TestImportLog_Refused(t *testing.T) {
	events := memory.NewEventStore()
	status, logged := loggedImport(t, events, events, "empty.ged", "")
	if status != http.StatusBadRequest {
		t.Fatalf("refused import = %d, want 400:\n%s", status, logged)
	}
	ended := logLines(logged, "GEDCOM import ended")
	if len(ended) != 1 || !strings.Contains(ended[0], "outcome=failed") || strings.Contains(ended[0], "error=") {
		t.Errorf("want one ended line, failed, with no error text, got:\n%s", logged)
	} else if !strings.Contains(ended[0], " by=") || !strings.Contains(ended[0], " client_ip=") {
		t.Errorf("the ended line of a refused file does not say who sent it: %s", ended[0])
	}
	if len(logLines(logged, "GEDCOM import storing")) != 0 {
		t.Errorf("a refused file logged that it started storing:\n%s", logged)
	}
}

func TestRecordXrefs(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    []string
	}{
		{"Family @F1@: child @I2@ not found", []string{"@F1@", "@I2@"}},
		{`Individual @I1@: NOTE under BIRT.SOUR not imported: "a note naming @I9@"`, []string{"@I1@"}},
		{`Individual @I1@: SOUR under SEX not imported: "say \"@S1@\" again"`, []string{"@I1@"}},
		{"Individual @I1@: invalid birth date 'ABT @I7@': bad", []string{"@I1@"}},
		{"Failed to import person @I3@ (John Smith): boom", []string{"@I3@"}},
		{`Media @M1@ ("Private @I4@") is linked to no person, family or source; not imported`, []string{"@M1@"}},
		{"CHAN change dates not imported on 4 people and families", []string{}},
	} {
		if got := recordXrefs(tc.message); !slices.Equal(got, tc.want) || got == nil {
			t.Errorf("recordXrefs(%q) = %#v, want %#v", tc.message, got, tc.want)
		}
	}
}

// TestImportLog_OneLine: a filename, client address or GEDCOM version with a
// line break logs on the import's one line and cannot forge another (CWE-117).
func TestImportLog_OneLine(t *testing.T) {
	var logged bytes.Buffer
	forged := "\nlevel=ERROR msg=forged\r\n"
	l := importLog{log: slog.New(slog.NewTextHandler(&logged, nil)), filename: "tree.ged" + forged}
	l.by.ClientIP = "192.0.2.1" + forged
	l.storing("5.5.1"+forged, 2)

	lines := strings.Split(strings.TrimSuffix(logged.String(), "\n"), "\n")
	if len(lines) != 1 || strings.ContainsAny(lines[0], "\r") {
		t.Fatalf("logged %d lines, want 1:\n%s", len(lines), logged.String())
	}
	for _, want := range []string{"tree.gedlevel=ERROR msg=forged", "gedcom_version=", "client_ip="} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("line %q lacks %q", lines[0], want)
		}
	}
}
