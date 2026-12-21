package command_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository/memory"
)

// TestImportGedcom_ProgressCoversEveryPhase is #2120's progress criterion: an
// import reports reading the file, then storing each record, then checking
// what it kept, and its storing reports end with every record done.
func TestImportGedcom_ProgressCoversEveryPhase(t *testing.T) {
	handler := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore())
	var reports []command.ImportProgress
	_, err := handler.ImportGedcom(context.Background(), command.ImportGedcomInput{
		Filename:   "test.ged",
		FileSize:   int64(len(minimalGedcom)),
		Reader:     strings.NewReader(minimalGedcom),
		OnProgress: func(p command.ImportProgress) { reports = append(reports, p) },
	})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}

	var phases []command.ImportPhase
	var lastStoring command.ImportProgress
	for _, p := range reports {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
		if p.Phase == command.ImportStoring {
			if p.Done < lastStoring.Done {
				t.Errorf("storing went back from %d to %d", lastStoring.Done, p.Done)
			}
			lastStoring = p
		}
	}
	want := []command.ImportPhase{command.ImportReading, command.ImportStoring, command.ImportChecking}
	if strings.Join(phaseNames(phases), ",") != strings.Join(phaseNames(want), ",") {
		t.Errorf("phases = %v, want %v", phases, want)
	}
	// Three persons, one family and their events at least.
	if lastStoring.Total < 4 || lastStoring.Done != lastStoring.Total {
		t.Errorf("last storing report = %+v, want every record of at least 4 done", lastStoring)
	}
}

func phaseNames(phases []command.ImportPhase) []string {
	names := make([]string, len(phases))
	for i, p := range phases {
		names[i] = string(p)
	}
	return names
}
