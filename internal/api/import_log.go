package api

import (
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/command"
)

// importLog writes the lines a GEDCOM import leaves in the server log (#2122):
// one when it starts storing, one per error and per warning of a completed
// import, and one when it ends. They name the import by the ID the API reports
// it by, and carry record xrefs and counts only, never a name, date or note
// text from the file: GET /gedcom/imports/{id} returns the text they leave
// out. README.md's "Import log" lists them.
type importLog struct {
	log      *slog.Logger
	id       uuid.UUID
	by       auth.Actor
	filename string
	size     int64
}

// storing logs that the import read the file, of GEDCOM version, and starts
// storing its records.
func (l importLog) storing(version string, records int64) {
	l.log.Info("GEDCOM import storing", "import", l.id, "by", l.by.UserID, "client_ip", oneLine(l.by.ClientIP),
		"file", oneLine(l.filename), "size", l.size, "gedcom_version", oneLine(version), "records", records)
}

// oneLine returns s, a value the client or the file sent, without line breaks,
// so it cannot forge a log line of its own (CWE-117) whatever handler logs it.
func oneLine(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}

// ended logs how the import ended, and who started it, took after it started:
// with result when it completed, else with err. last is its last progress,
// which says how far an import that did not complete got.
func (l importLog) ended(result *command.ImportGedcomResult, err error, last *GedcomImportProgress, took time.Duration) {
	attrs := []any{"import", l.id, "by", l.by.UserID, "client_ip", oneLine(l.by.ClientIP), "duration", took.Round(time.Millisecond)}
	if result != nil {
		for i, e := range result.Errors {
			l.log.Warn("GEDCOM import error", "import", l.id, "n", i+1, "xrefs", recordXrefs(e))
		}
		for i, w := range result.Warnings {
			l.log.Info("GEDCOM import warning", "import", l.id, "n", i+1, "xrefs", recordXrefs(w))
		}
		l.log.Info("GEDCOM import ended", append(attrs, "outcome", "completed",
			"persons", result.PersonsImported, "families", result.FamiliesImported,
			"sources", result.SourcesImported, "citations", result.CitationsImported,
			"repositories", result.RepositoriesImported, "events", result.EventsImported,
			"attributes", result.AttributesImported, "notes", result.NotesImported,
			"submitters", result.SubmittersImported, "associations", result.AssociationsImported,
			"lds_ordinances", result.LDSOrdinancesImported, "media", result.MediaImported,
			"warnings", len(result.Warnings), "errors", len(result.Errors))...)
		return
	}
	if last != nil {
		attrs = append(attrs, "phase", last.Phase, "done", last.Done, "total", last.Total)
	}
	switch {
	case errors.Is(err, command.ErrImportCancelled):
		// Stopped by a shutdown: err counts the records stored and quotes
		// nothing from the file.
		l.log.Warn("GEDCOM import ended", append(attrs, "outcome", "incomplete", "error", err.Error())...)
	case errors.Is(err, errImportPanicked):
		// The panic's value can quote the file; importFile logged it, with
		// its stack, on its own line.
		l.log.Warn("GEDCOM import ended", append(attrs, "outcome", "incomplete")...)
	default:
		// Any other error, such as a refused file; why is in the report, as
		// the reason can quote the file.
		l.log.Warn("GEDCOM import ended", append(attrs, "outcome", "failed")...)
	}
}

var (
	// quotedText is a quoted part of an import's warning or error, such as
	// a note's text or a date: double-quoted, as %q writes it, or single.
	quotedText = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'`)
	// recordXref is a GEDCOM cross-reference, such as @I12@.
	recordXref = regexp.MustCompile(`@[^@\s"'()]+@`)
)

// recordXrefs returns the xrefs of the records message names, outside its
// quoted text: all of it the log keeps.
func recordXrefs(message string) []string {
	xrefs := recordXref.FindAllString(quotedText.ReplaceAllString(message, ""), -1)
	if xrefs == nil {
		return []string{}
	}
	return xrefs
}
