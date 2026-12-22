package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository"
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
		wantVersion := "5.5.1" // known once the file is read
		if p.Phase == command.ImportReading {
			wantVersion = ""
		}
		if p.Version != wantVersion {
			t.Errorf("%s report version = %q, want %q", p.Phase, p.Version, wantVersion)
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

	// The record types it stores, in order, add up to its total (#2123); the
	// check's report carries them on.
	var types []string
	var sum int64
	for _, r := range lastStoring.Records {
		types = append(types, string(r.Type))
		sum += r.Count
	}
	if got := strings.Join(types, ","); got != "persons,families" || sum != lastStoring.Total {
		t.Errorf("records = %v (sum %d), want persons and families adding up to %d", lastStoring.Records, sum, lastStoring.Total)
	}
	checking := reports[len(reports)-1]
	if !lastStoring.CountsNotKept || !checking.CountsNotKept || len(checking.Records) != len(lastStoring.Records) {
		t.Errorf("checking report = %+v, want it to count what was not kept and keep the records", checking)
	}
}

func phaseNames(phases []command.ImportPhase) []string {
	names := make([]string, len(phases))
	for i, p := range phases {
		names[i] = string(p)
	}
	return names
}

// TestImportGedcom_StopsBetweenRecords: closing Stop stops the import before
// its next record, as a done context does, with every record before it stored
// whole (#2120). Here it closes as the third person starts, so the import
// stops before the family.
func TestImportGedcom_StopsBetweenRecords(t *testing.T) {
	read := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), read)
	stop := make(chan struct{})
	_, err := handler.ImportGedcom(context.Background(), command.ImportGedcomInput{
		Filename: "test.ged",
		FileSize: int64(len(minimalGedcom)),
		Reader:   strings.NewReader(minimalGedcom),
		Stop:     stop,
		OnProgress: func(p command.ImportProgress) {
			if p.Phase == command.ImportStoring && p.Done == 2 {
				close(stop)
			}
		},
	})
	if !errors.Is(err, command.ErrImportCancelled) {
		t.Fatalf("ImportGedcom after Stop = %v, want ErrImportCancelled", err)
	}
	if !strings.Contains(err.Error(), "while storing families, after storing 0 repositories, 0 sources, 3 persons") {
		t.Errorf("error = %v, want it to stop before the family, counting 3 persons", err)
	}
	_, total, err := read.ListPersons(context.Background(), repository.ListOptions{Limit: 10})
	if err != nil || total != 3 {
		t.Errorf("persons stored = %d (%v), want 3", total, err)
	}
}
