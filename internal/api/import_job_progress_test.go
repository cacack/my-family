package api

import (
	"context"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository/memory"
)

// TestImportProgress_FixtureImport is #2123's first criterion: across a
// fixture import, the reported percentage never goes down and never reaches
// 100 while the import runs, the final check included; the steps follow the
// file's record types in order, each done with its count once stored.
func TestImportProgress_FixtureImport(t *testing.T) {
	file, err := os.ReadFile("../../testdata/gedcom-5.5/royal92.ged")
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(0, 0)
	now := func() time.Time { clock = clock.Add(time.Millisecond); return clock }

	var progress importProgress
	var bodies []*GedcomImportProgress
	handler := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore())
	_, err = handler.ImportGedcom(context.Background(), command.ImportGedcomInput{
		Filename: "royal92.ged",
		FileSize: int64(len(file)),
		Reader:   strings.NewReader(string(file)),
		OnProgress: func(p command.ImportProgress) {
			progress.update(p, now)
			bodies = append(bodies, progress.body(clock))
		},
	})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}

	last := -1
	sawChecking := false
	for _, b := range bodies {
		if b.Percent == nil {
			if b.Phase != GedcomImportProgressPhaseChecking {
				t.Fatalf("no percentage while %s", b.Phase)
			}
			sawChecking = true
			continue
		}
		if sawChecking {
			t.Fatalf("a percentage (%d) after the check began", *b.Percent)
		}
		if *b.Percent < last || *b.Percent >= 100 {
			t.Fatalf("percent went from %d to %d, want it rising and under 100", last, *b.Percent)
		}
		last = *b.Percent
	}
	if !sawChecking || last < 99 {
		t.Errorf("last percent %d, checked %v: want 99 and then the check", last, sawChecking)
	}

	final := bodies[len(bodies)-1]
	var names []string
	for _, s := range final.Steps {
		names = append(names, string(s.Name))
		want := GedcomImportStepStateDone
		if s.Name == GedcomImportStepNameChecking {
			want = GedcomImportStepStateRunning
		}
		if s.State != want || (s.Name != GedcomImportStepNameChecking && s.Done != s.Total) {
			t.Errorf("step %+v at the check, want %s with its count", s, want)
		}
	}
	if got := strings.Join(names, ","); got != "reading,persons,families,events,attributes,submitters,checking" {
		t.Errorf("steps = %s", got)
	}
}

func TestImportProgress_Steps(t *testing.T) {
	records := []command.RecordCount{{Type: command.RecordPersons, Count: 3}, {Type: command.RecordFamilies, Count: 2}}
	tests := []struct {
		name   string
		latest command.ImportProgress
		want   string // name:state:done/total
	}{
		{
			name:   "reading",
			latest: command.ImportProgress{Phase: command.ImportReading, Done: 10, Total: 100},
			want:   "reading:running:10/100",
		},
		{
			name:   "the first record",
			latest: command.ImportProgress{Phase: command.ImportStoring, Done: 0, Total: 5, Records: records, CountsNotKept: true},
			want:   "reading:done:100/100 persons:running:0/3 families:pending:0/2 checking:pending:0/-1",
		},
		{
			name:   "the first of the second type",
			latest: command.ImportProgress{Phase: command.ImportStoring, Done: 3, Total: 5, Records: records},
			want:   "reading:done:100/100 persons:done:3/3 families:running:0/2",
		},
		{
			name:   "recording the import",
			latest: command.ImportProgress{Phase: command.ImportStoring, Done: 5, Total: 5, Records: records, CountsNotKept: true},
			want:   "reading:done:100/100 persons:done:3/3 families:done:2/2 checking:pending:0/-1",
		},
		{
			name:   "checking",
			latest: command.ImportProgress{Phase: command.ImportChecking, Total: -1, Records: records, CountsNotKept: true},
			want:   "reading:done:100/100 persons:done:3/3 families:done:2/2 checking:running:0/-1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := importProgress{read: command.ImportProgress{Phase: command.ImportReading, Done: 10, Total: 100}, latest: tt.latest}
			var got []string
			for _, s := range p.steps() {
				got = append(got, string(s.Name)+":"+string(s.State)+":"+itoa(s.Done)+"/"+itoa(s.Total))
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("steps = %s\nwant    %s", strings.Join(got, " "), tt.want)
			}
		})
	}
}

// A file of unknown size counts the bytes read as the reading step's total
// once read.
func TestImportProgress_ReadingOfUnknownSize(t *testing.T) {
	p := importProgress{read: command.ImportProgress{Phase: command.ImportReading, Done: 42, Total: -1},
		latest: command.ImportProgress{Phase: command.ImportStoring, Total: 1}}
	if s := p.steps()[0]; s.Done != 42 || s.Total != 42 || s.State != GedcomImportStepStateDone {
		t.Errorf("reading step = %+v, want 42 of 42 done", s)
	}
}

func TestImportProgress_Failures(t *testing.T) {
	p := importProgress{latest: command.ImportProgress{Phase: command.ImportStoring, Done: 1, Total: 3, Failures: 2, LastFailure: "Failed to import person @I2@"}}
	body := p.body(time.Unix(0, 0))
	if body.Failures != 2 || body.LastFailure == nil || *body.LastFailure != "Failed to import person @I2@" {
		t.Errorf("failures = %d, %v", body.Failures, body.LastFailure)
	}
	if none := (&importProgress{}).body(time.Unix(0, 0)); none.LastFailure != nil {
		t.Errorf("last failure without one = %q", *none.LastFailure)
	}
}

func TestEstimateRemaining(t *testing.T) {
	tests := []struct {
		name         string
		worked, work float64
		elapsed      time.Duration
		want         int64 // -1: none
	}{
		{"nothing done", 0, 100, time.Minute, -1},
		{"too soon", 50, 100, 9 * time.Second, -1},
		{"too little done", 9, 100, time.Minute, -1},
		{"a tenth over ten seconds", 10, 100, 10 * time.Second, 90},
		{"half", 50, 100, 30 * time.Second, 30},
		{"rounded up", 3, 10, 10 * time.Second, 24},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := estimateRemaining(tt.worked, tt.work, tt.elapsed)
			if (got == nil) != (tt.want < 0) || (got != nil && *got != tt.want) {
				t.Errorf("estimateRemaining = %v, want %d", got, tt.want)
			}
		})
	}
}

// Each record counts as the work of storing its type, so the estimate is not
// thrown by the slow types (people and families) being stored first.
func TestStoreWork(t *testing.T) {
	records := []command.RecordCount{
		{Type: command.RecordPersons, Count: 4},   // 2.5 each: 10
		{Type: command.RecordFamilies, Count: 2},  // 6 each: 12
		{Type: command.RecordCitations, Count: 5}, // 1.4 each: 7
		{Type: command.RecordEvents, Count: 3},    // 1 each: 3
		{Type: command.RecordNotes, Count: 8},     // not listed, 1 each: 8
	}
	tests := []struct {
		done   int64
		worked float64
	}{
		{0, 0},
		{2, 5},
		{4, 10},
		{5, 16},
		{6, 22},
		{11, 29},
		{14, 32},
		{22, 40},
	}
	for _, tt := range tests {
		worked, work := storeWork(records, tt.done)
		if math.Abs(worked-tt.worked) > 1e-9 || math.Abs(work-40) > 1e-9 {
			t.Errorf("storeWork(%d) = %v of %v, want %v of 40", tt.done, worked, work, tt.worked)
		}
	}
	if worked, work := storeWork(nil, 5); worked != 0 || work != 0 {
		t.Errorf("storeWork with no records = %v of %v, want none", worked, work)
	}
}

// The estimate is drawn from the time since storing began, not since the
// import started.
func TestImportProgress_EstimateFromStoring(t *testing.T) {
	start := time.Unix(0, 0)
	var p importProgress
	p.update(command.ImportProgress{Phase: command.ImportReading, Total: 10}, func() time.Time { return start })
	storing := start.Add(time.Hour)
	events := []command.RecordCount{{Type: command.RecordEvents, Count: 100}}
	p.update(command.ImportProgress{Phase: command.ImportStoring, Total: 100, Records: events}, func() time.Time { return storing })
	p.update(command.ImportProgress{Phase: command.ImportStoring, Done: 50, Total: 100, Records: events}, func() time.Time { return storing.Add(time.Minute) })
	body := p.body(storing.Add(20 * time.Second))
	if body.StoringSecondsRemaining == nil || *body.StoringSecondsRemaining != 20 {
		t.Errorf("estimate = %v, want 20 seconds", body.StoringSecondsRemaining)
	}
	if body.Percent == nil || *body.Percent != 49 {
		t.Errorf("percent = %v, want 49 (50 of 100 and finishing)", body.Percent)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Once the slower people are stored, the estimate counts the faster events
// left at their own cost: 10 people (25 of 100 work) took 10 s, so the 75
// events take 30 s, where counting records alike would say 75 s.
func TestImportProgress_EstimateWeighsRecordTypes(t *testing.T) {
	start := time.Unix(0, 0)
	records := []command.RecordCount{{Type: command.RecordPersons, Count: 10}, {Type: command.RecordEvents, Count: 75}}
	var p importProgress
	p.update(command.ImportProgress{Phase: command.ImportStoring, Total: 85, Records: records}, func() time.Time { return start })
	p.update(command.ImportProgress{Phase: command.ImportStoring, Done: 10, Total: 85, Records: records}, func() time.Time { return start })
	body := p.body(start.Add(10 * time.Second))
	if body.StoringSecondsRemaining == nil || *body.StoringSecondsRemaining != 30 {
		t.Errorf("estimate = %v, want 30 seconds", body.StoringSecondsRemaining)
	}
}
