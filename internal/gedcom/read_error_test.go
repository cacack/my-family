package gedcom_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/gedcom"
)

var errReadFailed = errors.New("connection dropped")

// failingReader yields r, then fails instead of reporting the end.
type failingReader struct{ r io.Reader }

func (f failingReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if errors.Is(err, io.EOF) {
		return n, errReadFailed
	}
	return n, err
}

// TestImport_ReadErrorFailsImport: a file the importer cannot read to its end
// is refused with the read error, not imported in part (#2116).
func TestImport_ReadErrorFailsImport(t *testing.T) {
	const gedcomData = "0 HEAD\n1 GEDC\n2 VERS 5.5\n0 @I1@ INDI\n1 NAME John /Doe/\n"
	_, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(),
		failingReader{strings.NewReader(gedcomData)})
	if !errors.Is(err, errReadFailed) {
		t.Fatalf("Import error = %v, want it to wrap %v", err, errReadFailed)
	}
	if len(persons) != 0 {
		t.Errorf("Import returned %d persons, want none", len(persons))
	}
}
