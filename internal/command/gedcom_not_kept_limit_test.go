package command

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/repository/memory"
)

// A file with more records than the limit is imported without counting what
// the import did not keep, and the result says so in its first warning, ahead
// of the store's own warnings (#1942).
func TestImportGedcom_NotKeptLimit(t *testing.T) {
	const file = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @R1@ REPO
1 NAME Archive
1 _SHELF B4
0 @I1@ INDI
1 NAME John /Doe/
0 @F1@ FAM
0 TRLR
`
	tests := []struct {
		name        string
		maxRecords  int
		wantNotKept int
		wantWarning bool
	}{
		{name: "at the limit", maxRecords: 3, wantNotKept: 2},
		{name: "above the limit", maxRecords: 2, wantWarning: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := NewHandler(memory.NewEventStore(), memory.NewReadModelStore())
			var last ImportProgress
			result, err := handler.importGedcom(context.Background(), ImportGedcomInput{
				Filename: "test.ged", Reader: strings.NewReader(file),
				OnProgress: func(p ImportProgress) { last = p },
			}, tt.maxRecords)
			if err != nil {
				t.Fatal(err)
			}
			// The progress says up front whether the check will run (#2123).
			if last.CountsNotKept == tt.wantWarning {
				t.Errorf("CountsNotKept = %v, want %v", last.CountsNotKept, !tt.wantWarning)
			}
			if result.PersonsImported != 1 || result.RepositoriesImported != 1 {
				t.Errorf("imported %d persons and %d repositories, want 1 and 1", result.PersonsImported, result.RepositoriesImported)
			}
			if result.NotKeptCounted == tt.wantWarning {
				t.Errorf("NotKeptCounted = %v, want %v", result.NotKeptCounted, !tt.wantWarning)
			}
			if len(result.NotKept) != tt.wantNotKept {
				t.Errorf("NotKept = %v, want %d entries", result.NotKept, tt.wantNotKept)
			}
			// The empty family F1 always adds warnings of its own.
			if len(result.Warnings) < 2 {
				t.Fatalf("warnings = %q, want the empty family's too", result.Warnings)
			}
			first := result.Warnings[0]
			warned := strings.Contains(first, "were not counted") && strings.Contains(first, "3 records")
			if warned != tt.wantWarning {
				t.Errorf("first warning says the lines not kept were not counted = %v, want %v (warnings %q)", warned, tt.wantWarning, result.Warnings)
			}
		})
	}
}

func TestRecordCount(t *testing.T) {
	got := recordCount(map[string]int{"INDI": 3, "INDI.NAME": 3, "FAM": 2, "FAM.HUSB": 2, "_X": 1})
	if got != 6 {
		t.Errorf("recordCount = %d, want 6", got)
	}
}

// BenchmarkImportGedcomNotKept records an import's time and peak heap with
// and without the not-kept pass (#1942). The file is about 2.5 records per
// person: run it with -benchtime=1x, as one import takes seconds, for example
//
//	go test ./internal/command -run '^$' -bench ImportGedcomNotKept -benchtime 1x
//
// and set people with MYFAMILY_BENCH_PEOPLE (default 100000).
func BenchmarkImportGedcomNotKept(b *testing.B) {
	people := 100_000
	if n, err := strconv.Atoi(os.Getenv("MYFAMILY_BENCH_PEOPLE")); err == nil && n > 0 {
		people = n
	}
	file := syntheticGedcom(people)
	for _, run := range []struct {
		name       string
		maxRecords int
		progress   bool
	}{
		{name: "with not-kept pass", maxRecords: math.MaxInt},
		{name: "without not-kept pass", maxRecords: 0},
		// Reporting progress, as the import job does (#2123).
		{name: "without not-kept pass, with progress", maxRecords: 0, progress: true},
	} {
		b.Run(run.name, func(b *testing.B) {
			var peak uint64
			for b.Loop() {
				runtime.GC()
				stop := samplePeakHeap(&peak)
				handler := NewHandler(memory.NewEventStore(), memory.NewReadModelStore())
				input := ImportGedcomInput{Filename: "bench.ged", FileSize: int64(len(file)), Reader: bytes.NewReader(file)}
				if run.progress {
					input.OnProgress = func(p ImportProgress) {
						benchProgress.mu.Lock()
						benchProgress.last = p
						benchProgress.mu.Unlock()
					}
				}
				_, err := handler.importGedcom(context.Background(), input, run.maxRecords)
				stop()
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(peak)/(1<<20), "peak-heap-MB")
			b.ReportMetric(float64(people), "people")
		})
	}
}

// benchProgress keeps the latest progress an import reports, under a lock, as
// the import job does.
var benchProgress struct {
	mu   sync.Mutex
	last ImportProgress
}

// samplePeakHeap raises peak to the most heap in use, sampled every 5ms until
// the returned stop is called.
func samplePeakHeap(peak *uint64) (stop func()) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	var done atomic.Bool
	finished := make(chan struct{})
	read := func() {
		metrics.Read(sample)
		if v := sample[0].Value.Uint64(); v > *peak {
			*peak = v
		}
	}
	go func() {
		defer close(finished)
		for !done.Load() {
			read()
			time.Sleep(5 * time.Millisecond)
		}
	}()
	return func() {
		done.Store(true)
		<-finished
		read()
	}
}

// syntheticGedcom is a GEDCOM file of people in couples with one child each,
// with names, births, a source citation and a note, so that the not-kept pass
// has real structures to export and compare.
func syntheticGedcom(people int) []byte {
	var buf bytes.Buffer
	buf.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n")
	buf.WriteString("0 @S1@ SOUR\n1 TITL Parish register\n")
	for i := 1; i <= people; i++ {
		sex := "M"
		if i%2 == 0 {
			sex = "F"
		}
		fmt.Fprintf(&buf, "0 @I%d@ INDI\n1 NAME Person%d /Family%d/\n1 SEX %s\n", i, i, i/10, sex)
		fmt.Fprintf(&buf, "1 BIRT\n2 DATE %d JAN %d\n2 PLAC Town%d, County%d\n2 SOUR @S1@\n3 PAGE Entry %d\n",
			1+i%28, 1700+i%300, i%500, i%50, i)
		fmt.Fprintf(&buf, "1 NOTE @N%d@\n0 @N%d@ NOTE Note for person %d\n", i, i, i)
	}
	for f := 1; 3*f <= people; f++ {
		fmt.Fprintf(&buf, "0 @F%d@ FAM\n1 HUSB @I%d@\n1 WIFE @I%d@\n1 CHIL @I%d@\n", f, 3*f-2, 3*f-1, 3*f)
	}
	buf.WriteString("0 TRLR\n")
	return buf.Bytes()
}
