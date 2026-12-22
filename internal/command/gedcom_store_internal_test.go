package command

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository/memory"
)

// runDirect is a savepointFunc that runs fn outside any transaction.
func runDirect(_ context.Context, fn func() error) error { return fn() }

// storeGedcom runs twice per import, so its result must not append into the
// parser's Warnings and Errors arrays: the second run would overwrite the
// first run's messages (#1861).
func TestStoreGedcom_DoesNotShareParserSlices(t *testing.T) {
	warnings := make([]string, 1, 4)
	warnings[0] = "parser warning"
	errs := make([]string, 1, 4)
	errs[0] = "parser error"
	parsed := parsedGedcom{result: &gedcom.ImportResult{Warnings: warnings, Errors: errs}}

	run := func(msg string) *ImportGedcomResult {
		r, err := NewHandler(memory.NewEventStore(), memory.NewReadModelStore()).storeGedcom(context.Background(), context.Background(), runDirect, uuid.New(), "", 0, parsed, nil)
		if err != nil {
			t.Fatalf("storeGedcom: %v", err)
		}
		r.Warnings = append(r.Warnings, msg)
		r.Errors = append(r.Errors, msg)
		return r
	}
	first := run("first")
	run("second")

	for name, got := range map[string][]string{"Warnings": first.Warnings, "Errors": first.Errors} {
		if got[len(got)-1] != "first" {
			t.Errorf("first run's %s = %q, overwritten by the second run", name, got)
		}
	}
	if warnings[:2][1] != "" || errs[:2][1] != "" {
		t.Errorf("parser slices written past their length: %q, %q", warnings[:2], errs[:2])
	}
}
