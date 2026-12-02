package command_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository/memory"
)

// An import's summary of what it did not keep is counted against what that
// import stored alone, so a tree that already holds data, even the same file,
// does not change it (#1861).
func TestImportGedcom_NotKeptIgnoresDataAlreadyStored(t *testing.T) {
	const file = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @R1@ REPO
1 NAME Archive
1 _SHELF B4
2 _ROW 3
0 @I1@ INDI
1 NAME John /Doe/
0 TRLR
`
	want := []gedcom.NotKept{{Path: "REPO._SHELF", Count: 1}, {Path: "REPO._SHELF._ROW", Count: 1}}
	ctx := context.Background()
	handler := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore())
	for _, run := range []string{"into an empty tree", "into a tree holding the same file"} {
		result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "test.ged", Reader: strings.NewReader(file)})
		if err != nil {
			t.Fatalf("%s: %v", run, err)
		}
		if !slices.Equal(result.NotKept, want) {
			t.Errorf("%s: NotKept = %v, want %v", run, result.NotKept, want)
		}
		if result.PersonsImported != 1 {
			t.Errorf("%s: PersonsImported = %d, want 1", run, result.PersonsImported)
		}
	}
}
