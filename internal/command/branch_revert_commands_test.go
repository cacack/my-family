package command_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// revertFixture writes a tree on main (restoreFixture.write) and on a branch
// event by event, merges the branch and reverts the merge.
type revertFixture struct {
	*restoreFixture
	branches *memory.BranchStore
	branch   *domain.Branch
}

func newRevertFixture(t *testing.T) *revertFixture {
	f := &revertFixture{
		restoreFixture: &restoreFixture{t: t, events: &restoreStore{EventStore: memory.NewEventStore()}, read: memory.NewReadModelStore()},
		branches:       memory.NewBranchStore(),
	}
	f.h = command.NewHandlerWithBranches(f.events, f.read, f.branches, memory.NewSnapshotStore(f.events.EventStore))
	return f
}

func (f *revertFixture) fork() {
	f.t.Helper()
	f.branch = f.newBranch("hypothesis")
}

func (f *revertFixture) newBranch(name string) *domain.Branch {
	f.t.Helper()
	branch, err := f.h.CreateBranch(context.Background(), name, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return branch
}

// change appends events to their stream on the branch and projects them.
func (f *revertFixture) change(streamType string, events ...domain.Event) uuid.UUID {
	f.t.Helper()
	ctx, scope := context.Background(), domain.BranchID(f.branch.ID)
	projector := repository.NewProjector(f.read, nil)
	id := events[0].AggregateID()
	for _, event := range events {
		if err := f.events.Append(ctx, id, streamType, []domain.Event{event}, -1, repository.AppendScope{BranchID: scope}); err != nil {
			f.t.Fatalf("append %s: %v", event.EventType(), err)
		}
		version, err := f.events.GetStreamVersion(ctx, id, scope)
		if err != nil {
			f.t.Fatal(err)
		}
		if err := projector.Project(ctx, event, version, scope); err != nil {
			f.t.Fatalf("project %s: %v", event.EventType(), err)
		}
	}
	return id
}

func (f *revertFixture) mergeBranch() {
	f.t.Helper()
	if res, err := f.h.MergeBranch(context.Background(), command.MergeBranchInput{BranchID: f.branch.ID}); err != nil {
		f.t.Fatalf("merge: %v (%+v)", err, res)
	}
}

func (f *revertFixture) log() []repository.StoredEvent {
	f.t.Helper()
	events, err := f.events.ReadAll(context.Background(), 0, 100000)
	if err != nil {
		f.t.Fatal(err)
	}
	return events
}

type decisions = map[uuid.UUID]command.RevertResolution

func (f *revertFixture) precheck(d decisions) *command.RevertPlan {
	f.t.Helper()
	before := len(f.log())
	plan, err := f.h.PrecheckRevert(context.Background(), command.PrecheckRevertInput{BranchID: f.branch.ID, Resolutions: d})
	if err != nil {
		f.t.Fatalf("precheck: %v", err)
	}
	if len(f.log()) != before {
		f.t.Fatal("the precheck wrote to the log")
	}
	return plan
}

// revert reverts the merge and returns the event types it added, sorted.
func (f *revertFixture) revert(d decisions) []string {
	f.t.Helper()
	before := len(f.log())
	planned := f.precheck(d)
	res, err := f.h.RevertMerge(context.Background(), command.RevertMergeInput{BranchID: f.branch.ID, Resolutions: d})
	if err != nil {
		f.t.Fatalf("revert: %v (%+v)", err, res)
	}
	if !reflect.DeepEqual(res.Plan.Records, planned.Records) {
		f.t.Errorf("the revert lists\n%+v\nand the precheck listed\n%+v", res.Plan.Records, planned.Records)
	}
	var added []string
	for _, evt := range f.log()[before:] {
		added = append(added, evt.EventType)
	}
	if added[0] != "BranchMergeReverted" {
		f.t.Errorf("the revert's first event is %s, want its record", added[0])
	}
	added = added[1:]
	slices.Sort(added)
	return added
}

// refused checks that the revert is refused with want and writes nothing.
func (f *revertFixture) refusedWith(d decisions, want error) *command.RevertPlan {
	f.t.Helper()
	before := len(f.log())
	res, err := f.h.RevertMerge(context.Background(), command.RevertMergeInput{BranchID: f.branch.ID, Resolutions: d})
	if !errors.Is(err, want) {
		f.t.Fatalf("revert: err = %v, want %v", err, want)
	}
	if len(f.log()) != before {
		f.t.Error("a refused revert wrote to the log")
	}
	if res == nil {
		return nil
	}
	return res.Plan
}

func (f *revertFixture) wantAdded(got []string, want ...string) {
	f.t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("the revert wrote %v, want %v", got, want)
	}
}

func (f *revertFixture) row(id uuid.UUID) *repository.PersonReadModel {
	f.t.Helper()
	return must(f.read.GetPerson(context.Background(), domain.MainBranchID, id))
}

func outcomeOf(t *testing.T, plan *command.RevertPlan, id uuid.UUID) command.RevertOutcome {
	t.Helper()
	for _, r := range plan.Records {
		if r.StreamID == id {
			return r.Outcome
		}
	}
	t.Fatalf("the plan has no record %s: %+v", id, plan.Records)
	return ""
}

func newPerson(given string) domain.PersonCreated {
	return domain.NewPersonCreated(domain.NewPerson(given, "Sample"))
}

func newSource(title string) domain.SourceCreated {
	return domain.NewSourceCreated(domain.NewSource(title, domain.SourceBook))
}

func newCitation(source, owner uuid.UUID) domain.CitationCreated {
	return domain.NewCitationCreated(domain.NewCitation(source, domain.FactPersonBirth, owner))
}

func updatePerson(id uuid.UUID, changes map[string]any) domain.Event {
	return domain.NewPersonUpdated(id, changes)
}

// TestRevertMerge_AppendOnly (#842, ES-002): a revert adds events and rewrites
// none, and each one says which merge it reverts, by whom and why.
func TestRevertMerge_AppendOnly(t *testing.T) {
	f := newRevertFixture(t)
	ada := f.person("Ada")
	f.fork()
	bob := f.change("Person", newPerson("Bob"))
	f.change("Person", updatePerson(ada, map[string]any{"notes": "From the register"}))
	f.mergeBranch()
	before := f.log()

	ctx := domain.ContextWithActor(context.Background(), "user-7")
	res, err := f.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: f.branch.ID, Reason: "  Another parish  "})
	if err != nil {
		t.Fatal(err)
	}
	after := f.log()
	for i := range before {
		a, b := after[i], before[i]
		if a.ID != b.ID || a.Position != b.Position || a.Version != b.Version || a.EventType != b.EventType ||
			!a.Timestamp.Equal(b.Timestamp) || !bytes.Equal(a.Data, b.Data) || !bytes.Equal(a.Metadata, b.Metadata) {
			t.Errorf("event %d was rewritten:\nbefore %+v\nafter  %+v", i, b, a)
		}
	}

	added := after[len(before):]
	record, ok := must(added[0].DecodeEvent()).(domain.BranchMergeReverted)
	if !ok || added[0].StreamID != f.branch.ID || added[0].BranchID != domain.BranchID(f.branch.ID) {
		t.Fatalf("the first event is %+v, want the record on the branch's stream", added[0])
	}
	if record.Reason != "Another parish" || record.RevertedRecordCount != 2 || must(added[0].DecodeMetadata()).UserID != "user-7" {
		t.Errorf("record = %+v", record)
	}
	if len(added) != 3 {
		t.Fatalf("the revert added %d events, want 3", len(added))
	}
	for _, evt := range added[1:] {
		meta := must(evt.DecodeMetadata())
		if meta.UserID != "user-7" || meta.RevertsMerge == nil {
			t.Fatalf("%s metadata = %+v", evt.EventType, meta)
		}
		if p := meta.RevertsMerge; p.BranchID != f.branch.ID || p.BranchName != "hypothesis" || p.ClaimID != record.ClaimID ||
			p.RevertID != record.ID || !p.RevertedAt.Equal(record.Timestamp) || p.Reason != "Another parish" {
			t.Errorf("%s names the revert as %+v", evt.EventType, p)
		}
	}
	if f.row(bob) != nil || f.row(ada).Notes != "" {
		t.Error("the merge was not undone")
	}
	if res.Branch.Status != domain.BranchStatusMerged || res.Branch.RevertedAt == nil || !res.Branch.RevertedAt.Equal(res.RevertedAt) {
		t.Errorf("branch = %+v", res.Branch)
	}
	if want := map[string]int{"person": 2}; res.Plan.RecordCount != 2 || !maps.Equal(res.Plan.CountsByType, want) {
		t.Errorf("counts = %d, %v", res.Plan.RecordCount, res.Plan.CountsByType)
	}
}

// TestRevertMerge_OnceOnly: a reverted merge is complete, and can be neither
// reverted again nor resumed; a branch never merged and one that did not
// finish are refused too.
func TestRevertMerge_OnceOnly(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	ada := f.person("Ada")
	f.fork()
	f.change("Person", updatePerson(ada, map[string]any{"notes": "New"}))
	f.refusedWith(nil, command.ErrMergeNotClaimed)
	if plan := f.precheck(nil); !errors.Is(plan.Refusal, command.ErrMergeNotClaimed) {
		t.Errorf("precheck of an active branch: refusal = %v", plan.Refusal)
	}
	f.mergeBranch()
	f.revert(nil)

	f.refusedWith(nil, command.ErrMergeAlreadyReverted)
	if plan := f.precheck(nil); !errors.Is(plan.Refusal, command.ErrMergeAlreadyReverted) {
		t.Errorf("precheck of a reverted merge: refusal = %v", plan.Refusal)
	}
	if _, err := f.h.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: f.branch.ID}); !errors.Is(err, command.ErrMergeAlreadyReverted) {
		t.Errorf("resume: err = %v, want ErrMergeAlreadyReverted", err)
	}
	state, err := f.h.MergeCompleteness(ctx, must(f.branches.Get(ctx, f.branch.ID)))
	if err != nil || state.State != command.MergeStateComplete {
		t.Errorf("completeness = %+v, %v, want complete", state, err)
	}

	if _, err := f.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: uuid.New()}); !errors.Is(err, repository.ErrBranchNotFound) {
		t.Errorf("no such branch: err = %v", err)
	}
	if _, err := command.NewHandler(f.events, f.read).PrecheckRevert(ctx, command.PrecheckRevertInput{}); !errors.Is(err, command.ErrBranchStoreRequired) {
		t.Errorf("no branch store: err = %v", err)
	}
}

// TestRevertMerge_Incomplete: a merge a resume still has work to do for is
// refused, whether its replay or only its claim's projection was cut short.
func TestRevertMerge_Incomplete(t *testing.T) {
	ctx := context.Background()
	e := newFailureEnv()
	branch := seedBranchEdits(t, e)
	e.store.FailAt(3)
	if _, err := e.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID}); !errors.Is(err, command.ErrMergePartiallyApplied) {
		t.Fatalf("merge: err = %v, want ErrMergePartiallyApplied", err)
	}
	e.store.FailAt(0)
	if _, err := e.handler.RevertMerge(ctx, command.RevertMergeInput{BranchID: branch.ID}); !errors.Is(err, command.ErrMergeIncomplete) {
		t.Errorf("revert: err = %v, want ErrMergeIncomplete", err)
	}
	if _, err := e.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: branch.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.handler.RevertMerge(ctx, command.RevertMergeInput{BranchID: branch.ID}); err != nil {
		t.Errorf("revert of the finished merge: %v", err)
	}
}

// TestRevertMerge_BeforeProvenance: a merge from before #832 stamped nothing
// on what it replayed, which is known by the branch events' own ids.
func TestRevertMerge_BeforeProvenance(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	ada := f.person("Ada")
	f.fork()
	edit := updatePerson(ada, map[string]any{"notes": "New", "gender": "female"})
	f.change("Person", edit)
	created := newPerson("Bob")
	bob := f.change("Person", created)

	claim := domain.NewBranchMerged(f.branch.ID, f.branch.BasePosition, f.log()[len(f.log())-1].Position, "", map[uuid.UUID]int64{ada: f.version(ada), bob: 0})
	version := must(f.events.GetStreamVersion(ctx, f.branch.ID, domain.BranchID(f.branch.ID)))
	mustDo(f.events.Append(ctx, f.branch.ID, "branch", []domain.Event{claim}, version, repository.AppendScope{BranchID: domain.BranchID(f.branch.ID)}))
	mustDo(repository.NewProjector(f.read, f.branches).Project(ctx, claim, version+1, domain.BranchID(f.branch.ID)))
	f.write("Person", edit)
	f.write("Person", created)
	// Main's own edit afterwards is not the merge's.
	f.write("Person", updatePerson(ada, map[string]any{"gender": "female", "birth_place": "Leeds"}))

	f.wantAdded(f.revert(nil), "PersonUpdated", "PersonDeleted")
	if got := f.row(ada); got.Notes != "" || got.Gender != domain.GenderUnknown && got.Gender != "" || got.BirthPlace != "Leeds" {
		t.Errorf("Ada = %+v", got)
	}
	if f.row(bob) != nil {
		t.Error("Bob is still there")
	}
}

// TestRevertMerge_Stale (ADR-019 §5): a record attached between the plan and
// the append would go with one the revert deletes, with no one asked, so the
// revert is refused; and of two reverts at once, the second is told so.
func TestRevertMerge_Stale(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	ada := f.person("Ada")
	f.fork()
	source := newSource("Register")
	f.change("Source", source)
	f.mergeBranch()

	var citation uuid.UUID
	f.events.beforeAppend = func() { citation = f.write("Citation", newCitation(source.SourceID, ada)) }
	before := len(f.log())
	_, err := f.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: f.branch.ID})
	if !errors.Is(err, command.ErrMergeRevertStale) {
		t.Fatalf("revert: err = %v, want ErrMergeRevertStale", err)
	}
	if len(f.log()) != before+1 || must(f.branches.Get(ctx, f.branch.ID)).RevertedAt != nil {
		t.Error("the stale revert stored something")
	}
	if must(f.read.GetCitation(ctx, domain.MainBranchID, citation)) == nil || must(f.read.GetSource(ctx, domain.MainBranchID, source.SourceID)) == nil {
		t.Error("the stale revert removed something")
	}

	f.events.beforeAppend = func() {
		if _, err := f.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: f.branch.ID, Resolutions: decisions{source.SourceID: command.RevertRevert}}); err != nil {
			t.Errorf("the revert that wins: %v", err)
		}
	}
	_, err = f.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: f.branch.ID, Resolutions: decisions{source.SourceID: command.RevertRevert}})
	if !errors.Is(err, command.ErrMergeAlreadyReverted) {
		t.Errorf("the revert that loses: err = %v, want ErrMergeAlreadyReverted", err)
	}
}

// TestRevertMerge_LaterEdits (ADR-019 §4): what main changed since is judged
// by value, field by field, and decided record by record.
func TestRevertMerge_LaterEdits(t *testing.T) {
	setup := func(t *testing.T) (*revertFixture, uuid.UUID) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		f.write("Person", updatePerson(ada, map[string]any{"birth_place": "York", "notes": "Before"}))
		f.fork()
		f.change("Person", updatePerson(ada, map[string]any{"birth_place": "Hull", "notes": "Merged", "birth_date": "1815"}))
		f.mergeBranch()
		return f, ada
	}

	t.Run("a field the merge did not set is kept", func(t *testing.T) {
		f, ada := setup(t)
		f.write("Person", updatePerson(ada, map[string]any{"death_place": "Bath"}))
		f.wantAdded(f.revert(nil), "PersonUpdated")
		if p := f.row(ada); p.BirthPlace != "York" || p.Notes != "Before" || p.BirthDateRaw != "" || p.DeathPlace != "Bath" {
			t.Errorf("Ada = %+v", p)
		}
	})
	t.Run("a value changed and put back is no conflict", func(t *testing.T) {
		f, ada := setup(t)
		f.write("Person", updatePerson(ada, map[string]any{"birth_place": "Leeds"}), updatePerson(ada, map[string]any{"birth_place": "Hull"}))
		f.revert(nil)
		if p := f.row(ada); p.BirthPlace != "York" {
			t.Errorf("birth place = %q", p.BirthPlace)
		}
	})
	t.Run("a value already undone needs nothing", func(t *testing.T) {
		f, ada := setup(t)
		f.write("Person", updatePerson(ada, map[string]any{"birth_place": "York", "notes": "Before", "birth_date": nil}))
		plan := f.refusedWith(nil, command.ErrMergeNothingToRevert)
		if got := outcomeOf(t, plan, ada); got != command.RevertAlreadyUndone {
			t.Errorf("outcome = %s", got)
		}
		if plan := f.precheck(nil); !errors.Is(plan.Refusal, command.ErrMergeNothingToRevert) {
			t.Errorf("precheck refusal = %v", plan.Refusal)
		}
	})
	t.Run("another value needs a decision", func(t *testing.T) {
		f, ada := setup(t)
		f.write("Person", updatePerson(ada, map[string]any{"birth_place": "Leeds", "birth_date": "1816"}))
		plan := f.refusedWith(nil, command.ErrMergeRevertConflicts)
		if len(plan.Conflicts) != 1 {
			t.Fatalf("conflicts = %+v", plan.Conflicts)
		}
		c := plan.Conflicts[0]
		if c.StreamID != ada || c.EntityName != "Ada Sample" || c.Reason != command.RevertConflictChanged ||
			!slices.Equal(c.SupportedResolutions, []command.RevertResolution{command.RevertRevert, command.RevertKeep}) {
			t.Errorf("conflict = %+v", c)
		}
		text := func(s *string) string {
			if s == nil {
				return "-"
			}
			return *s
		}
		var fields []string
		for _, v := range c.Fields {
			fields = append(fields, fmt.Sprintf("%s: %s, %s, %s", v.Label, text(v.Before), text(v.After), text(v.Now)))
		}
		if want := []string{"Birth date: -, 1815, 1816", "Birth place: York, Hull, Leeds"}; !slices.Equal(fields, want) {
			t.Errorf("fields = %q, want %q", fields, want)
		}
	})
	t.Run("revert takes the earlier value", func(t *testing.T) {
		f, ada := setup(t)
		f.write("Person", updatePerson(ada, map[string]any{"birth_place": "Leeds"}))
		f.revert(decisions{ada: command.RevertRevert})
		if p := f.row(ada); p.BirthPlace != "York" || p.Notes != "Before" {
			t.Errorf("Ada = %+v", p)
		}
	})
	t.Run("keep leaves the whole record", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		bob := f.person("Bob")
		f.fork()
		f.change("Person", updatePerson(ada, map[string]any{"notes": "Merged", "birth_place": "Hull"}))
		f.change("Person", updatePerson(bob, map[string]any{"notes": "Merged"}))
		f.mergeBranch()
		f.write("Person", updatePerson(ada, map[string]any{"birth_place": "Leeds"}))
		f.wantAdded(f.revert(decisions{ada: command.RevertKeep}), "PersonUpdated")
		if p := f.row(ada); p.Notes != "Merged" || p.BirthPlace != "Leeds" || f.row(bob).Notes != "" {
			t.Errorf("Ada = %+v, Bob = %+v", p, f.row(bob))
		}
	})
	t.Run("a record without a conflict can be kept", func(t *testing.T) {
		f, ada := setup(t)
		plan := f.precheck(decisions{ada: command.RevertKeep})
		if got := outcomeOf(t, plan, ada); got != command.RevertKept || plan.RecordCount != 0 {
			t.Errorf("outcome = %s, count = %d", got, plan.RecordCount)
		}
		f.refusedWith(decisions{ada: command.RevertKeep}, command.ErrMergeNothingToRevert)
	})
	t.Run("decisions the plan has no use for are refused", func(t *testing.T) {
		f, ada := setup(t)
		f.refusedWith(decisions{uuid.New(): command.RevertKeep}, command.ErrUnknownResolution)
		f.refusedWith(decisions{ada: "branch"}, command.ErrUnknownResolution)
		ctx := context.Background()
		for name, tc := range map[string]struct {
			input command.RevertMergeInput
			want  error
		}{
			"a rationale alone": {command.RevertMergeInput{Rationales: map[uuid.UUID]string{ada: "why"}}, command.ErrUnknownResolution},
			"a state alone":     {command.RevertMergeInput{States: map[uuid.UUID]string{ada: "x"}}, command.ErrUnknownResolution},
			"a long reason":     {command.RevertMergeInput{Reason: strings.Repeat("x", 1001)}, command.ErrRevertReasonTooLong},
			"a long rationale":  {command.RevertMergeInput{Resolutions: decisions{ada: command.RevertRevert}, Rationales: map[uuid.UUID]string{ada: strings.Repeat("x", 1001)}}, domain.ErrResolutionRationaleTooLong},
		} {
			tc.input.BranchID = f.branch.ID
			if _, err := f.h.RevertMerge(ctx, tc.input); !errors.Is(err, tc.want) {
				t.Errorf("%s: err = %v, want %v", name, err, tc.want)
			}
		}
	})
}

// TestRevertMerge_ChangedSinceDecided (#2254): a decision made against a state
// its record is no longer in is asked for again, whatever changed, and one
// whose record is as it was holds, whatever else did.
func TestRevertMerge_ChangedSinceDecided(t *testing.T) {
	ctx := context.Background()
	note := func(f *revertFixture, id uuid.UUID, text any) {
		f.write("Person", updatePerson(id, map[string]any{"notes": text}))
	}
	residence := func(person uuid.UUID) domain.LifeEventCreated {
		return domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &person, FactType: domain.FactPersonResidence}
	}
	revertOrKeep, keep := []command.RevertResolution{command.RevertRevert, command.RevertKeep}, []command.RevertResolution{command.RevertKeep}
	// The merge edits Ada's notes and creates Bob, who then gets a residence.
	for name, tc := range map[string]struct {
		change func(f *revertFixture, ada, bob, home uuid.UUID)
		// again is the record to be decided again, if any: "ada" or "bob".
		again     string
		reason    command.RevertConflictReason
		supported []command.RevertResolution
	}{
		"another record": {change: func(f *revertFixture, _, _, _ uuid.UUID) { f.person("Eve") }},
		"changed and put back": {change: func(f *revertFixture, ada, _, _ uuid.UUID) {
			note(f, ada, "Later")
			note(f, ada, "Mine")
		}},
		"the value again": {
			change: func(f *revertFixture, ada, _, _ uuid.UUID) { note(f, ada, "Later") },
			again:  "ada", reason: command.RevertConflictChanged, supported: revertOrKeep,
		},
		"back to what the merge left": {
			change: func(f *revertFixture, ada, _, _ uuid.UUID) { note(f, ada, "Merged") },
			again:  "ada", reason: command.RevertConflictChanged, supported: revertOrKeep,
		},
		"back to what it was before the merge": {
			change: func(f *revertFixture, ada, _, _ uuid.UUID) { note(f, ada, nil) },
			again:  "ada", reason: command.RevertConflictChanged, supported: keep,
		},
		"another record attached": {
			change: func(f *revertFixture, _, bob, _ uuid.UUID) { f.write("event", residence(bob)) },
			again:  "bob", reason: command.RevertConflictAttached, supported: revertOrKeep,
		},
		"the attached record edited": {
			change: func(f *revertFixture, _, _, home uuid.UUID) {
				f.write("event", domain.NewLifeEventUpdated(home, map[string]any{"place": "Bath"}))
			},
			again: "bob", reason: command.RevertConflictAttached, supported: revertOrKeep,
		},
		"merged away": {
			change: func(f *revertFixture, _, bob, _ uuid.UUID) {
				eve := f.person("Eve")
				if _, err := f.h.MergePersons(ctx, command.MergePersonsInput{
					SurvivorID: eve, MergedID: bob, SurvivorVersion: f.version(eve), MergedVersion: f.version(bob),
				}); err != nil {
					f.t.Fatal(err)
				}
			},
			again: "bob", reason: command.RevertConflictMergedAway, supported: keep,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRevertFixture(t)
			ada := f.person("Ada")
			f.fork()
			bob := f.change("Person", newPerson("Bob"))
			f.change("Person", updatePerson(ada, map[string]any{"notes": "Merged"}))
			f.mergeBranch()
			note(f, ada, "Mine")
			home := f.write("event", residence(bob))
			ids := map[string]uuid.UUID{"ada": ada, "bob": bob}

			statesOf := func(plan *command.RevertPlan) map[uuid.UUID]string {
				states := map[uuid.UUID]string{}
				for _, c := range plan.Conflicts {
					states[c.StreamID] = c.State
				}
				return states
			}
			input := command.RevertMergeInput{
				BranchID: f.branch.ID, Resolutions: decisions{ada: command.RevertRevert, bob: command.RevertRevert},
				States: statesOf(f.precheck(nil)),
			}
			if len(input.States) != 2 {
				t.Fatalf("states = %v, want Ada's and Bob's", input.States)
			}
			tc.change(f, ada, bob, home)

			before := len(f.log())
			res, err := f.h.RevertMerge(ctx, input)
			if tc.again == "" {
				if err != nil {
					t.Fatalf("revert: %v", err)
				}
				return
			}
			if !errors.Is(err, command.ErrMergeRevertConflicts) || len(f.log()) != before {
				t.Fatalf("revert: err = %v, want ErrMergeRevertConflicts and nothing stored", err)
			}
			for _, c := range res.Plan.Conflicts {
				changed := c.StreamID == ids[tc.again]
				if (c.State != input.States[c.StreamID]) != changed {
					t.Errorf("%s has changed = %v", c.EntityName, !changed)
				}
				if changed && (c.Reason != tc.reason || !slices.Equal(c.SupportedResolutions, tc.supported)) {
					t.Errorf("conflict = %+v", c)
				}
			}
			input.States = statesOf(res.Plan)
			if _, listed := input.States[ids[tc.again]]; !listed {
				t.Fatalf("conflicts = %+v", res.Plan.Conflicts)
			}
			input.Resolutions[ids[tc.again]] = command.RevertKeep
			if _, err := f.h.RevertMerge(ctx, input); err != nil && !errors.Is(err, command.ErrMergeNothingToRevert) {
				t.Errorf("the revert decided again: %v", err)
			}
		})
	}
}

// TestRevertMerge_CitationUnderAnAttachedEvent (#2271): a citation of a life
// event the revert would remove is never deleted or changed without being
// shown. Where undoing a source the merge created would take the citation,
// editing it asks about the source again. Where the citation would stay, the
// revert is refused before and after the edit, even if the event is all it
// cites that the revert removes.
func TestRevertMerge_CitationUnderAnAttachedEvent(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	for name, tc := range map[string]struct {
		sourceOfMerge bool
		eventOfMerge  bool // the merge adds the event, to a person of main's own
		want          error
	}{
		"of a source the merge created":             {sourceOfMerge: true, want: command.ErrMergeRevertConflicts},
		"of a source of main's own":                 {want: command.ErrMergeRevertBlocked},
		"of an event the merge added to main's own": {eventOfMerge: true, want: command.ErrMergeRevertBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRevertFixture(t)
			ada := f.person("Ada")
			source := f.source("Census")
			f.fork()
			bob := f.change("Person", newPerson("Bob"))
			f.change("Person", updatePerson(ada, map[string]any{"notes": "Merged"}))
			if tc.sourceOfMerge {
				source = f.change("Source", domain.SourceCreated{BaseEvent: domain.NewBaseEvent(), SourceID: uuid.New(), SourceType: domain.SourceBook, Title: "Parish register"})
			}
			owner, home := bob, uuid.New()
			if tc.eventOfMerge {
				owner = ada
			}
			residence := domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: home, PersonID: &owner, FactType: domain.FactPersonResidence}
			if tc.eventOfMerge {
				f.change("event", residence)
				f.mergeBranch()
			} else {
				f.mergeBranch()
				f.write("event", residence)
			}
			citation := f.write("Citation", domain.CitationCreated{BaseEvent: domain.NewBaseEvent(), CitationID: uuid.New(), SourceID: source,
				FactType: domain.FactPersonResidence, FactOwnerID: owner, FactID: &home, Page: "1"})

			// Every conflict is decided as the precheck shows it.
			input := command.RevertMergeInput{BranchID: f.branch.ID, Resolutions: decisions{}, States: map[uuid.UUID]string{}}
			for _, c := range f.precheck(nil).Conflicts {
				input.Resolutions[c.StreamID], input.States[c.StreamID] = command.RevertRevert, c.State
			}
			if _, asked := input.Resolutions[source]; asked != tc.sourceOfMerge {
				t.Fatalf("decisions = %v, want one about the source: %v", input.Resolutions, tc.sourceOfMerge)
			}
			removed := bob
			if tc.eventOfMerge {
				removed = home
			}
			wantBlocked := func(plan *command.RevertPlan) {
				t.Helper()
				if !slices.ContainsFunc(plan.Blockers, func(b command.RevertBlocker) bool {
					return b.StreamID == removed && b.ReferencedID == citation && b.Kind == command.RevertBlockerStillReferenced
				}) {
					t.Errorf("blockers = %+v, want the citation's", plan.Blockers)
				}
			}
			if !tc.sourceOfMerge {
				wantBlocked(f.refusedWith(input.Resolutions, tc.want))
			}
			f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"page": "2"}))

			before := len(f.log())
			res, err := f.h.RevertMerge(ctx, input)
			if !errors.Is(err, tc.want) || res == nil || res.Plan == nil || len(f.log()) != before {
				t.Fatalf("revert: err = %v (%+v), want %v, a plan and nothing stored", err, res, tc.want)
			}
			for _, c := range res.Plan.Conflicts {
				if changed := c.StreamID == source; (c.State != input.States[c.StreamID]) != changed {
					t.Errorf("%s has changed = %v", c.EntityName, !changed)
				}
			}
			if !tc.sourceOfMerge {
				wantBlocked(res.Plan)
			}
			if c := must(f.read.GetCitation(ctx, main, citation)); c == nil || c.Page != "2" || f.row(bob) == nil || must(f.read.GetEvent(ctx, main, home)) == nil {
				t.Errorf("the refused revert changed something: citation = %+v", c)
			}
		})
	}
}

// TestRevertMerge_DecidedAgainThenAnother (#2254): a record decided again that
// no longer conflicts stays listed, unchanged, while another is refused, so
// that its decision is not lost.
func TestRevertMerge_DecidedAgainThenAnother(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	ada, eve := f.person("Ada"), f.person("Eve")
	note := func(id uuid.UUID, text string) {
		f.write("Person", updatePerson(id, map[string]any{"notes": text}))
	}
	f.fork()
	for _, id := range []uuid.UUID{ada, eve} {
		f.change("Person", updatePerson(id, map[string]any{"notes": "Merged"}))
	}
	f.mergeBranch()
	note(ada, "Mine")
	note(eve, "Mine")
	input := command.RevertMergeInput{
		BranchID: f.branch.ID, Resolutions: decisions{ada: command.RevertRevert, eve: command.RevertRevert},
		States: map[uuid.UUID]string{},
	}
	for _, c := range f.precheck(nil).Conflicts {
		input.States[c.StreamID] = c.State
	}
	refused := func() command.RevertConflict {
		t.Helper()
		res, err := f.h.RevertMerge(ctx, input)
		if !errors.Is(err, command.ErrMergeRevertConflicts) {
			t.Fatalf("revert: err = %v, want ErrMergeRevertConflicts", err)
		}
		var listed command.RevertConflict
		for _, c := range res.Plan.Conflicts {
			input.States[c.StreamID] = c.State
			if c.StreamID == ada {
				listed = c
			}
		}
		return listed
	}

	note(ada, "Merged")
	asked := refused()
	if asked.StreamID != ada || asked.Detail == "" {
		t.Fatalf("Ada is not asked again: %+v", asked)
	}
	input.Resolutions[ada] = command.RevertKeep
	note(eve, "Later")
	if again := refused(); !reflect.DeepEqual(again, asked) {
		t.Errorf("Ada is listed as %+v, want %+v", again, asked)
	}
	if _, err := f.h.RevertMerge(ctx, input); err != nil {
		t.Fatal(err)
	}
	if a, e := f.row(ada).Notes, f.row(eve).Notes; a != "Merged" || e != "" {
		t.Errorf("notes = %q and %q, want Ada's kept and Eve's undone", a, e)
	}
}

// TestRevertMerge_CreatedSince: a record the merge created that has changed or
// had records attached since needs a decision, one deleted since does not, and
// one merged away can only be kept.
func TestRevertMerge_CreatedSince(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	setup := func(t *testing.T) (f *revertFixture, ada, bob uuid.UUID) {
		f = newRevertFixture(t)
		ada = f.person("Ada")
		f.fork()
		bob = f.change("Person", newPerson("Bob"))
		f.change("Person", updatePerson(ada, map[string]any{"notes": "Merged"}))
		f.mergeBranch()
		return f, ada, bob
	}
	t.Run("changed", func(t *testing.T) {
		f, _, bob := setup(t)
		f.write("Person", updatePerson(bob, map[string]any{"notes": "Mine"}))
		plan := f.refusedWith(nil, command.ErrMergeRevertConflicts)
		if c := plan.Conflicts[0]; c.StreamID != bob || c.Reason != command.RevertConflictChanged || len(c.Fields) != 1 {
			t.Errorf("conflict = %+v", c)
		}
		f.wantAdded(f.revert(decisions{bob: command.RevertRevert}), "PersonDeleted", "PersonUpdated")
	})
	t.Run("attached", func(t *testing.T) {
		f, _, bob := setup(t)
		residence := f.write("event", domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &bob, FactType: domain.FactPersonResidence})
		plan := f.refusedWith(nil, command.ErrMergeRevertConflicts)
		c := plan.Conflicts[0]
		if c.StreamID != bob || c.Reason != command.RevertConflictAttached || len(c.Attached) != 1 || c.Attached[0].StreamID != residence || c.Attached[0].EntityName == "" {
			t.Errorf("conflict = %+v", c)
		}
		f.revert(decisions{bob: command.RevertRevert})
		if must(f.read.GetEvent(ctx, main, residence)) != nil {
			t.Error("the life event outlived its person")
		}
	})
	t.Run("deleted since", func(t *testing.T) {
		f, ada, bob := setup(t)
		f.write("Person", domain.NewPersonDeleted(bob, ""))
		if got := outcomeOf(t, f.precheck(nil), bob); got != command.RevertAlreadyUndone {
			t.Errorf("outcome = %s", got)
		}
		f.wantAdded(f.revert(nil), "PersonUpdated")
		record := must(f.log()[len(f.log())-2].DecodeEvent()).(domain.BranchMergeReverted)
		if !slices.Equal(record.AlreadyUndoneStreamIDs, []uuid.UUID{bob}) || f.row(ada).Notes != "" {
			t.Errorf("record = %+v", record)
		}
	})
	t.Run("merged away", func(t *testing.T) {
		f, ada, bob := setup(t)
		if _, err := f.h.MergePersons(ctx, command.MergePersonsInput{
			SurvivorID: ada, MergedID: bob, SurvivorVersion: f.version(ada), MergedVersion: f.version(bob),
		}); err != nil {
			t.Fatal(err)
		}
		plan := f.refusedWith(nil, command.ErrMergeRevertConflicts)
		c := plan.Conflicts[0]
		if c.StreamID != bob || c.Reason != command.RevertConflictMergedAway || !slices.Equal(c.SupportedResolutions, []command.RevertResolution{command.RevertKeep}) ||
			!strings.Contains(c.Detail, "Ada Sample") {
			t.Errorf("conflict = %+v", c)
		}
		f.refusedWith(decisions{bob: command.RevertRevert}, command.ErrUnsupportedResolution)
		f.revert(decisions{bob: command.RevertKeep})
	})
	t.Run("another person merged into it", func(t *testing.T) {
		f, ada, bob := setup(t)
		if _, err := f.h.MergePersons(ctx, command.MergePersonsInput{
			SurvivorID: bob, MergedID: ada, SurvivorVersion: f.version(bob), MergedVersion: f.version(ada),
		}); err != nil {
			t.Fatal(err)
		}
		plan := f.precheck(nil)
		i := slices.IndexFunc(plan.Conflicts, func(c command.RevertConflict) bool { return c.StreamID == bob })
		if i < 0 || !slices.ContainsFunc(plan.Conflicts[i].Attached, func(a command.AttachedRecord) bool { return a.StreamID == ada }) {
			t.Errorf("conflicts = %+v", plan.Conflicts)
		}
	})
}

// TestRevertMerge_AddedTo (#2269): each record the merge created names the
// records of the plan it was added to. Keeping one of those leaves it to be
// deleted, unless it is kept too.
func TestRevertMerge_AddedTo(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	addedTo := func(f *revertFixture, plan *command.RevertPlan, id uuid.UUID, want ...uuid.UUID) {
		f.t.Helper()
		i := slices.IndexFunc(plan.Records, func(r command.RevertRecord) bool { return r.StreamID == id })
		if i < 0 {
			f.t.Fatalf("the plan has no record %s: %+v", id, plan.Records)
		}
		if got := plan.Records[i].AddedTo; !slices.Equal(got, want) {
			f.t.Errorf("%s %q was added to %v, want %v", plan.Records[i].EntityType, plan.Records[i].EntityName, got, want)
		}
	}
	census := func(person uuid.UUID) domain.LifeEventCreated {
		return domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &person, FactType: domain.FactPersonCensus, Place: "Norwich"}
	}

	// But for an attribute, which no command creates on a branch.
	t.Run("a person with records of every kind", func(t *testing.T) {
		f := newRevertFixture(t)
		ada, untouched := f.person("Ada"), f.person("Untouched")
		f.fork()
		bob, carl := f.change("Person", newPerson("Bob")), f.change("Person", newPerson("Carl"))
		f.change("Person", updatePerson(ada, map[string]any{"notes": "Merged"}))
		event := f.change("event", census(bob))
		source := f.change("Source", newSource("Register"))
		cited := newCitation(source, bob)
		cited.FactType, cited.FactID = domain.FactPersonCensus, &event
		citation := f.change("Citation", cited)
		friend := f.change("Association", domain.NewAssociationCreated(domain.NewAssociation(bob, carl, "godparent")))
		photo := f.change("Media", newMedia(bob, "Portrait"))
		analysis := f.change("EvidenceAnalysis", domain.NewEvidenceAnalysisCreated(&domain.EvidenceAnalysis{
			ID: uuid.New(), FactType: domain.FactPersonCensus, SubjectID: bob, FactID: &event, CitationIDs: []uuid.UUID{citation}, Conclusion: "He lived there",
		}))
		family := domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: &bob}
		f.change("Family", family)
		tag := f.change("MediaTag", domain.NewMediaTagCreated(domain.NewMediaTag(photo, &carl, 2, 2, nil, nil)))
		disagreement := domain.NewEvidenceConflict(domain.FactPersonCensus, bob, []uuid.UUID{analysis}, "Two places")
		disagreement.FactID = &event
		conflict := f.change("EvidenceConflict", domain.NewEvidenceConflictDetected(disagreement))
		search := f.change("ResearchLog", domain.NewResearchLogCreated(domain.NewResearchLog(bob, "person", "Parish chest", "Burials",
			domain.ResearchOutcomeFound, time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC))))
		argued := domain.NewProofSummary(domain.FactPersonCensus, bob, "He lived there", "The register")
		argued.FactID = &event
		proof := f.change("ProofSummary", domain.NewProofSummaryCreated(argued))
		pair := must(domain.NewDuplicatePair(bob, carl))
		dismissed := f.change("DuplicatePair", domain.NewDuplicateDismissed(pair, "Different parents"))
		wedding := f.change("event", domain.LifeEventCreated{
			BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), FamilyID: &family.FamilyID, FactType: domain.FactFamilyMarriage, Place: "Norwich",
		})
		scan := newMedia(bob, "Register page")
		scan.CitationID = &citation
		page := f.change("Media", scan)
		onMain := f.change("event", census(ada))
		elsewhere := f.change("event", census(untouched))
		f.mergeBranch()

		plan := f.precheck(nil)
		for id, want := range map[uuid.UUID][]uuid.UUID{
			event: {bob}, citation: {source, bob, event}, friend: {bob, carl}, photo: {bob}, analysis: {bob, event},
			tag: {photo, carl}, conflict: {bob, event}, search: {bob}, proof: {bob, event},
			dismissed: {pair.Person1ID, pair.Person2ID}, wedding: {family.FamilyID}, page: {bob, citation},
			// Merely edited, or a record of its own.
			ada: nil, bob: nil, source: nil, family.FamilyID: nil,
			// A person main already had, whom the merge edited or left alone.
			onMain: {ada}, elsewhere: nil,
		} {
			addedTo(f, plan, id, want...)
		}
	})

	for name, along := range map[string]bool{"kept alone": false, "kept with its life event": true} {
		t.Run(name, func(t *testing.T) {
			f := newRevertFixture(t)
			f.fork()
			bob, carl := f.change("Person", newPerson("Bob")), f.change("Person", newPerson("Carl"))
			event, other := f.change("event", census(bob)), f.change("event", census(bob))
			f.mergeBranch()
			d, want := decisions{bob: command.RevertKeep}, command.RevertDeleted
			if along {
				d[event], want = command.RevertKeep, command.RevertKept
			}
			plan := f.precheck(d)
			addedTo(f, plan, event, bob)
			if got := outcomeOf(t, plan, event); got != want {
				t.Errorf("outcome = %s, want %s", got, want)
			}
			f.revert(d)
			if f.row(bob) == nil || f.row(carl) != nil {
				t.Error("the kept person is gone, or the other one is still there")
			}
			if there := must(f.read.GetEvent(ctx, main, event)) != nil; there != along {
				t.Errorf("the life event is there = %v, want %v", there, along)
			}
			if must(f.read.GetEvent(ctx, main, other)) != nil {
				t.Error("the life event nobody kept is still there")
			}
		})
	}

	t.Run("a dismissed pair kept with its persons", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		f.fork()
		bob := f.change("Person", newPerson("Bob"))
		f.change("Person", newPerson("Carl")) // something left to revert
		pair := must(domain.NewDuplicatePair(ada, bob))
		dismissed := f.change("DuplicatePair", domain.NewDuplicateDismissed(pair, "Different parents"))
		f.mergeBranch()
		plan := f.precheck(decisions{bob: command.RevertKeep})
		addedTo(f, plan, dismissed, bob)
		if got := outcomeOf(t, plan, dismissed); got != command.RevertDeleted {
			t.Errorf("outcome = %s, want %s", got, command.RevertDeleted)
		}
		f.revert(decisions{bob: command.RevertKeep, dismissed: command.RevertKeep})
		if must(f.read.GetDuplicateDismissal(ctx, main, dismissed)) == nil {
			t.Error("the dismissal kept with its person is gone")
		}
	})

	t.Run("a person merged into another since", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		f.fork()
		bob := f.change("Person", newPerson("Bob"))
		f.change("Person", updatePerson(ada, map[string]any{"notes": "Merged"}))
		event := f.change("event", census(bob))
		f.mergeBranch()
		if _, err := f.h.MergePersons(ctx, command.MergePersonsInput{
			SurvivorID: ada, MergedID: bob, SurvivorVersion: f.version(ada), MergedVersion: f.version(bob),
		}); err != nil {
			t.Fatal(err)
		}
		addedTo(f, f.precheck(nil), event, bob, ada)
		f.revert(decisions{bob: command.RevertKeep, event: command.RevertKeep})
		if got := must(f.read.GetEvent(ctx, main, event)); got == nil || got.OwnerID != ada {
			t.Errorf("life event = %+v, want it on Ada", got)
		}
	})
}

// TestRevertMerge_DeletedSince: a record the merge deleted comes back with
// what went with it, unless it was restored or deleted again, or something
// else it depends on has gone since.
func TestRevertMerge_DeletedSince(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	f := newRevertFixture(t)
	ada := f.person("Ada")
	friend := f.person("Friend")
	other := f.person("Other")
	godparent := domain.NewAssociationCreated(domain.NewAssociation(ada, friend, "godparent"))
	witness := domain.NewAssociationCreated(domain.NewAssociation(ada, other, "witness"))
	f.write("Association", godparent)
	f.write("Association", witness)
	note := domain.NewNoteCreated(domain.NewNote("Restored by hand"))
	f.write("Note", note)
	f.fork()
	f.change("Person", domain.NewPersonDeleted(ada, ""))
	f.change("Note", domain.NewNoteDeleted(note.NoteID, ""))
	f.mergeBranch()

	f.write("Note", domain.NewNoteRestored(note))
	f.write("Person", domain.NewPersonDeleted(friend, ""))
	plan := f.precheck(nil)
	for id, want := range map[uuid.UUID]command.RevertOutcome{
		ada: command.RevertRestored, witness.AssociationID: command.RevertRestored,
		godparent.AssociationID: command.RevertStayingGone, note.NoteID: command.RevertAlreadyUndone,
	} {
		if got := outcomeOf(t, plan, id); got != want {
			t.Errorf("%s: outcome = %s, want %s", id, got, want)
		}
	}
	f.wantAdded(f.revert(nil), "PersonRestored", "AssociationRestored")
	if f.row(ada) == nil || must(f.read.GetAssociation(ctx, main, witness.AssociationID)) == nil {
		t.Error("the deleted records did not come back")
	}
}

// TestRevertMerge_Blockers (ADR-019 §4): an outcome that would leave main
// inconsistent is refused, naming both records.
func TestRevertMerge_Blockers(t *testing.T) {
	blocked := func(f *revertFixture, d decisions, kind command.RevertBlockerKind, record, other uuid.UUID) {
		f.t.Helper()
		plan := f.refusedWith(d, command.ErrMergeRevertBlocked)
		for _, b := range plan.Blockers {
			if b.Kind == kind && b.StreamID == record && b.ReferencedID == other && b.EntityName != "" && b.ReferencedName != "" &&
				strings.Contains(b.Message, b.EntityName) && strings.Contains(b.Message, b.ReferencedName) {
				return
			}
		}
		f.t.Errorf("blockers = %+v, want %s of %s and %s", plan.Blockers, kind, record, other)
	}

	t.Run("a family of main's links a person the merge created", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		f.fork()
		bob := f.change("Person", newPerson("Bob"))
		f.mergeBranch()
		family := domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: &ada}
		f.write("Family", family, domain.NewChildLinkedToFamily(domain.NewFamilyChild(family.FamilyID, bob, domain.ChildBiological)))
		blocked(f, nil, command.RevertBlockerStillReferenced, bob, family.FamilyID)
	})
	t.Run("a kept citation of a source that goes", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		f.fork()
		source := newSource("Register")
		f.change("Source", source)
		citation := newCitation(source.SourceID, ada)
		f.change("Citation", citation)
		f.mergeBranch()
		blocked(f, decisions{citation.CitationID: command.RevertKeep}, command.RevertBlockerDeletesKept, source.SourceID, citation.CitationID)
	})
	t.Run("a restored citation whose source is gone", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		source := newSource("Register")
		f.write("Source", source)
		citation := newCitation(source.SourceID, ada)
		f.write("Citation", citation)
		f.fork()
		f.change("Citation", domain.NewCitationDeleted(citation.CitationID, ""))
		f.mergeBranch()
		f.write("Source", domain.NewSourceDeleted(source.SourceID, ""))
		blocked(f, nil, command.RevertBlockerMissingReference, citation.CitationID, source.SourceID)
	})
	t.Run("a person their own ancestor", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		bob := f.person("Bob")
		link := func(family, child uuid.UUID) domain.Event {
			return domain.NewChildLinkedToFamily(domain.NewFamilyChild(family, child, domain.ChildBiological))
		}
		first := domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: &ada}
		second := domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: &bob}
		f.write("Family", first, link(first.FamilyID, bob))
		f.write("Family", second)
		f.fork()
		f.change("Family", domain.NewChildUnlinkedFromFamily(first.FamilyID, bob))
		f.mergeBranch()
		f.write("Family", link(second.FamilyID, ada))
		blocked(f, nil, command.RevertBlockerOwnAncestor, first.FamilyID, bob)
	})
	t.Run("a note main's records point to", func(t *testing.T) {
		f := newRevertFixture(t)
		ada := f.person("Ada")
		f.fork()
		created := domain.NewNoteCreated(domain.NewNote("Baptism"))
		created.GedcomXref = "@N9@"
		f.change("Note", created)
		f.mergeBranch()
		f.write("Person", updatePerson(ada, map[string]any{"notes": "@N9@"}))
		blocked(f, nil, command.RevertBlockerStillReferenced, created.NoteID, ada)
	})
}
