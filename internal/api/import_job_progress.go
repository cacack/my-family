package api

import (
	"math"
	"time"

	"github.com/cacack/my-family/internal/command"
)

// When a running import's estimate of the time left to store its records is
// shown (#2123): once it has done at least estimateMinShare of the work of
// storing them (see storeCost) over at least estimateMinElapsed. Before that
// the rate it would be drawn from is too short to trust, so the import
// reports its progress without a time. The estimate does not cover the check
// that follows (command.ImportChecking): measured at 0.7 to 1.6 times the
// storing, it is too unlike it to be estimated from its rate.
const (
	estimateMinShare   = 0.1
	estimateMinElapsed = 10 * time.Second
)

// storeCost is the work of storing one record of a type, relative to an event
// (1, as is any type not listed), for the estimate of the time left (#2123).
// Measured on SQLite, on two synthetic trees of 6,000 people and royal92.ged:
// a person takes about 2.5 times an event, a family 4 to 10 times (it grows
// with the tree) and a citation about 1.4 times. Counting every record alike
// put the estimate up to 2.5 times too high, since people and families are
// stored first; weighted, it was within 30% at a quarter, half and three
// quarters of the records.
var storeCost = map[command.RecordType]float64{
	command.RecordPersons:   2.5,
	command.RecordFamilies:  6,
	command.RecordCitations: 1.4,
}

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
		worked, work := storeWork(latest.Records, latest.Done)
		body.StoringSecondsRemaining = estimateRemaining(worked, work, now.Sub(p.storingSince))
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

// storeWork returns the work of storing records, as storeCost weighs it, and
// how much of it is done once done of them are stored, in their order.
func storeWork(records []command.RecordCount, done int64) (worked, work float64) {
	for _, r := range records {
		cost, ok := storeCost[r.Type]
		if !ok {
			cost = 1
		}
		work += cost * float64(r.Count)
		worked += cost * float64(min(max(done, 0), r.Count))
		done -= r.Count
	}
	return worked, work
}

// estimateRemaining estimates the seconds left to do work, worked of it done
// over elapsed, at the rate so far; nil until estimateMinShare of it is done
// over at least estimateMinElapsed.
func estimateRemaining(worked, work float64, elapsed time.Duration) *int64 {
	if worked <= 0 || elapsed < estimateMinElapsed || worked < estimateMinShare*work {
		return nil
	}
	seconds := int64(math.Ceil(elapsed.Seconds() * (work - worked) / worked))
	return &seconds
}
