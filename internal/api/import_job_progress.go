package api

import (
	"math"
	"time"

	"github.com/cacack/my-family/internal/command"
)

// When a running import's estimate of the time left to store its records is
// shown (#2123): once it has stored at least estimateMinShare of them over at
// least estimateMinElapsed. Before that the rate it would be drawn from is
// too short to trust, so the import reports its progress without a time. The
// estimate does not cover the check that follows (command.ImportChecking),
// whose rate cannot be measured.
const (
	estimateMinShare   = 0.1
	estimateMinElapsed = 10 * time.Second
)

// importProgress is how far a running import has got, as the import
// reported it (#2123).
type importProgress struct {
	latest command.ImportProgress // the latest report
	read   command.ImportProgress // the latest report of reading the file
	// storingSince is when the import began storing records; zero before.
	storingSince time.Time
}

// update records report, made at now().
func (p *importProgress) update(report command.ImportProgress, now func() time.Time) {
	if report.Phase == command.ImportReading {
		p.read = report
	}
	if report.Phase == command.ImportStoring && p.storingSince.IsZero() {
		p.storingSince = now()
	}
	p.latest = report
}

// body is p as the API reports it at now.
func (p *importProgress) body(now time.Time) *GedcomImportProgress {
	latest := p.latest
	body := &GedcomImportProgress{
		Phase:    GedcomImportProgressPhase(latest.Phase),
		Done:     latest.Done,
		Total:    latest.Total,
		Steps:    p.steps(),
		Failures: latest.Failures,
	}
	if latest.LastFailure != "" {
		body.LastFailure = &latest.LastFailure
	}
	switch latest.Phase {
	case command.ImportReading:
		percent := 0
		body.Percent = &percent
	case command.ImportStoring:
		// The one more is finishing the import, so 100 is never reported
		// while it runs.
		percent := int(latest.Done * 100 / (latest.Total + 1))
		body.Percent = &percent
		body.StoringSecondsRemaining = estimateRemaining(latest.Done, latest.Total, now.Sub(p.storingSince))
	}
	return body
}

// steps lists the steps of the import as far as they are known: reading the
// file, then storing each type of record it holds, then checking what it kept.
func (p *importProgress) steps() []GedcomImportStep {
	latest := p.latest
	reading := GedcomImportStep{Name: GedcomImportStepNameReading, State: GedcomImportStepStateRunning,
		Done: p.read.Done, Total: p.read.Total}
	if latest.Phase != command.ImportReading {
		reading.State = GedcomImportStepStateDone
		if reading.Total >= 0 {
			reading.Done = reading.Total
		} else {
			reading.Total = reading.Done
		}
	}
	steps := make([]GedcomImportStep, 0, len(latest.Records)+2)
	steps = append(steps, reading)

	// Before each record the import reports the records done so far, so the
	// type being stored is the first whose records are not all done.
	var before int64 // the records of the types before this one
	for _, r := range latest.Records {
		step := GedcomImportStep{Name: GedcomImportStepName(r.Type), State: GedcomImportStepStatePending, Total: r.Count}
		switch {
		case latest.Phase != command.ImportStoring || latest.Done >= before+r.Count:
			step.State, step.Done = GedcomImportStepStateDone, r.Count
		case latest.Done >= before:
			step.State, step.Done = GedcomImportStepStateRunning, latest.Done-before
		}
		before += r.Count
		steps = append(steps, step)
	}

	if latest.CountsNotKept {
		checking := GedcomImportStep{Name: GedcomImportStepNameChecking, State: GedcomImportStepStatePending, Total: -1}
		if latest.Phase == command.ImportChecking {
			checking.State = GedcomImportStepStateRunning
		}
		steps = append(steps, checking)
	}
	return steps
}

// estimateRemaining estimates the seconds left to store total records, done
// of them stored over elapsed, at the rate so far; nil until estimateMinShare
// of them are stored over at least estimateMinElapsed.
func estimateRemaining(done, total int64, elapsed time.Duration) *int64 {
	if done <= 0 || elapsed < estimateMinElapsed || float64(done) < estimateMinShare*float64(total) {
		return nil
	}
	seconds := int64(math.Ceil(elapsed.Seconds() * float64(total-done) / float64(done)))
	return &seconds
}
