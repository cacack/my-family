package command_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/failstoretest"
)

// The failure-injection suite (#1957): every command that appends is run with
// a failure injected at each of its appends in turn, and must leave the event
// log and the read model exactly as they were. ADR-014 makes this true by
// construction for a command that writes through executeStreams; this suite
// catches the next command that does not.

// failureEnv is one fresh set of in-memory stores behind a handler whose event
// store fails on demand.
type failureEnv struct {
	*branchFixture
	store     *failstoretest.Store
	snapshots repository.SnapshotStore
}

func newFailureEnv() *failureEnv {
	var store *failstoretest.Store
	var snapshots repository.SnapshotStore
	f := newBranchFixtureWith(branchFixtureDeps{
		wrapEvents: func(inner repository.EventStore) repository.EventStore {
			store = failstoretest.New(inner)
			return store
		},
		wrapPositions: func(inner repository.SnapshotStore) repository.SnapshotStore {
			snapshots = inner
			return inner
		},
	})
	return &failureEnv{branchFixture: f, store: store, snapshots: snapshots}
}

// projectedState is everything the handler's projector writes: the read
// model, the branch registry and the snapshot store.
type projectedState struct {
	read      repository.ReadModelStore
	branches  repository.BranchStore
	snapshots repository.SnapshotStore
}

func (e *failureEnv) state() projectedState {
	return projectedState{read: e.readStore, branches: e.branchStore, snapshots: e.snapshots}
}

// diff names each part of s that differs from want.
func (s projectedState) diff(want projectedState) []string {
	var changed []string
	if !reflect.DeepEqual(s.read, want.read) {
		changed = append(changed, "read model changed")
	}
	if !reflect.DeepEqual(s.branches, want.branches) {
		changed = append(changed, "branch store changed")
	}
	if !reflect.DeepEqual(s.snapshots, want.snapshots) {
		changed = append(changed, "snapshot store changed")
	}
	return changed
}

// failureCase seeds what a command needs through e.handler, with the store
// not yet armed, and returns the call under test.
type failureCase func(t *testing.T, e *failureEnv) func(ctx context.Context) error

// knownPartial is a command's ADR-014 exception: the failing appends (1-based)
// at which it is known to leave earlier appends behind, and why.
type knownPartial struct {
	reason  string
	appends []int
}

// knownPartialWrites names the commands that still store earlier appends when
// a later one fails, each with ADR-014's reason (#1956). Only the listed
// appends are exempt: a leak at any other append fails, and so does a listed
// append that stops leaking, so the entry is trimmed.
var knownPartialWrites = map[string]knownPartial{
	"ImportGedcom":                 {"bulk import: a record whose append fails is reported and the others are stored (ADR-018, #1956)", []int{1, 2, 3, 4, 5, 6}},
	"MergeBranch":                  {"claim and replay are separate appends by design (ADR-014, #1956)", []int{2, 3}},
	"ResumeMerge":                  {"replays the remaining streams one append each (ADR-014, #1956)", []int{2}},
	"RegenerateSidewaysThumbnails": {"each photo's thumbnail stands alone, and a rerun does the rest (ADR-014, #2029)", []int{2}},
	"PromoteBranchResearchLogs":    {"each log is an independent promotion (ADR-014, #1956)", []int{2}},
}

// nonAppendingMethods are the Handler's exported methods that never append.
var nonAppendingMethods = map[string]string{
	"WithBranch":         "returns a branch-scoped copy of the handler",
	"WithTreeTransactor": "returns a copy of the handler whose imports use a transactor",
	"WithMediaFiles":     "returns a copy of the handler that stores files in the media directory",
	"WithMediaLibrary":   "returns a copy of the handler that finds imported items' files in the media library",
	"MergeCompleteness":  "reads a branch's merge state",
	"PrecheckMerge":      "reads a merge's blockers",
	"PrecheckRevert":     "plans a merge's revert",
	"RecordedImport":     "reads an import's GedcomImported event",
}

// TestFailureInjection_CoversEveryCommand fails until a new Handler method is
// added to failureCases or nonAppendingMethods, so no command skips the suite.
func TestFailureInjection_CoversEveryCommand(t *testing.T) {
	cases := failureCases()
	handlerType := reflect.TypeOf(&command.Handler{})
	exported := map[string]bool{}
	for i := 0; i < handlerType.NumMethod(); i++ {
		name := handlerType.Method(i).Name
		exported[name] = true
		_, isCase := cases[name]
		_, isReadOnly := nonAppendingMethods[name]
		switch {
		case isCase && isReadOnly:
			t.Errorf("%s is both a failure case and a non-appending method", name)
		case !isCase && !isReadOnly:
			t.Errorf("Handler.%s has no failure-injection case: add one to failureCases, or to nonAppendingMethods if it never appends", name)
		}
	}
	for _, names := range []map[string]bool{keys(cases), keys(nonAppendingMethods), keys(knownPartialWrites)} {
		for name := range names {
			if !exported[name] {
				t.Errorf("%s is listed but is not a Handler method", name)
			}
		}
	}
}

func keys[V any](m map[string]V) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// TestFailureInjection_FailedCommandLeavesNothingBehind runs each command
// once per append it makes, failing that append, and requires the injected
// error back with the log and every projected store unchanged.
func TestFailureInjection_FailedCommandLeavesNothingBehind(t *testing.T) {
	cases := failureCases()
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			runFailureCase(t, cases[name], knownPartialWrites[name])
		})
	}
}

// maxInjectedAppends bounds the loop for a command that never stops appending.
const maxInjectedAppends = 50

func runFailureCase(t *testing.T, seed failureCase, known knownPartial) {
	ctx := context.Background()
	exempt := map[int]bool{}
	for _, n := range known.appends {
		exempt[n] = true
	}
	var leaks []string
	for n := 1; ; n++ {
		if n > maxInjectedAppends {
			t.Fatalf("still appending after %d appends", maxInjectedAppends)
		}
		e := newFailureEnv()
		call := runSeed(t, seed, e)
		before := logSize(t, e.eventStore)
		stateBefore := projectLog(t, e)
		if changed := e.state().diff(stateBefore); len(changed) > 0 {
			t.Fatalf("the seeded stores differ from a projection of their log (%s), so the suite cannot compare them", strings.Join(changed, "; "))
		}

		e.store.FailAt(n)
		err := call(ctx)
		fired, written := e.store.Fired(), e.store.Written()
		e.store.FailAt(0)

		if !fired {
			if n == 1 {
				t.Fatalf("the command made no append (err = %v); fix its seed or list it in nonAppendingMethods", err)
			}
			if err != nil {
				t.Fatalf("the command failed with no injected failure: %v", err)
			}
			break
		}

		// The error contract holds at every append, exempt or not: a known
		// partial write still has to report the failure.
		if !errors.Is(err, failstoretest.ErrInjected) {
			t.Errorf("failing append %d: returned %v, not the injected failure", n, err)
		}
		var problems []string
		if got := logSize(t, e.eventStore); got != before {
			problems = append(problems, describeLeak(before, got, written))
		}
		problems = append(problems, e.state().diff(stateBefore)...)
		if len(problems) == 0 {
			if exempt[n] {
				t.Errorf("knownPartialWrites lists append %d (%s) but it now leaves nothing behind: remove it", n, known.reason)
			}
			continue
		}
		msg := fmt.Sprintf("failing append %d: %s", n, strings.Join(problems, "; "))
		if exempt[n] {
			leaks = append(leaks, msg)
			delete(exempt, n)
		} else {
			t.Error(msg)
		}
	}
	for n := range exempt {
		t.Errorf("knownPartialWrites lists append %d (%s) but the command makes fewer appends: remove it", n, known.reason)
	}
	if len(leaks) > 0 {
		t.Logf("known failure, %s:\n  %s", known.reason, strings.Join(leaks, "\n  "))
	}
}

func describeLeak(before, after int, written [][]repository.StreamAppend) string {
	var streams []string
	for _, call := range written {
		for _, a := range call {
			streams = append(streams, a.StreamType+" "+a.StreamID.String())
		}
	}
	return fmt.Sprintf("log grew from %d to %d events (appends that reached the store: %s)", before, after, strings.Join(streams, ", "))
}

// projectLog returns fresh stores projected from the log. The seeded stores
// must equal them, so they stand in for a copy of the stores as they were
// before the command.
func projectLog(t *testing.T, e *failureEnv) projectedState {
	t.Helper()
	ctx := context.Background()
	fresh := projectedState{
		read:      memory.NewReadModelStore(),
		branches:  memory.NewBranchStore(),
		snapshots: memory.NewSnapshotStore(e.eventStore),
	}
	projector := repository.NewProjectorWithSnapshots(fresh.read, fresh.branches, fresh.snapshots)
	stored, err := e.eventStore.ReadAll(ctx, 0, 100000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	for i := range stored {
		event, err := stored[i].DecodeEvent()
		if err != nil {
			t.Fatalf("decode %s: %v", stored[i].EventType, err)
		}
		if err := projector.Project(ctx, event, stored[i].Version, stored[i].BranchID); err != nil {
			t.Fatalf("project %s: %v", stored[i].EventType, err)
		}
	}
	return fresh
}

// runSeed runs seed, failing the test if a must in it panics.
func runSeed(t *testing.T, seed failureCase, e *failureEnv) (call func(context.Context) error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatal(r)
		}
	}()
	return seed(t, e)
}

// must returns v, or panics on err, which runSeed turns into a test failure.
func must[T any](v T, err error) T {
	mustDo(err)
	return v
}

func mustDo(err error) {
	if err != nil {
		panic(fmt.Sprintf("seed: %v", err))
	}
}

func ignoreResult[T any](_ T, err error) error { return err }

// seedPerson creates a mainline person.
func seedPerson(t *testing.T, e *failureEnv, given string) *command.CreatePersonResult {
	t.Helper()
	return must(e.handler.CreatePerson(context.Background(), command.CreatePersonInput{GivenName: given, Surname: "Example"}))
}

func seedSource(t *testing.T, e *failureEnv) *command.CreateSourceResult {
	t.Helper()
	return must(e.handler.CreateSource(context.Background(), command.CreateSourceInput{SourceType: "book", Title: "Parish register"}))
}

func seedCitation(t *testing.T, e *failureEnv) *command.CreateCitationResult {
	t.Helper()
	person, source := seedPerson(t, e, "Ada"), seedSource(t, e)
	return must(e.handler.CreateCitation(context.Background(), command.CreateCitationInput{
		SourceID: source.ID, FactType: string(domain.FactPersonBirth), FactOwnerID: person.ID, Page: "12",
	}))
}

func seedFamily(t *testing.T, e *failureEnv) *command.CreateFamilyResult {
	t.Helper()
	p1, p2 := seedPerson(t, e, "Ada"), seedPerson(t, e, "Bob")
	return must(e.handler.CreateFamily(context.Background(), command.CreateFamilyInput{Partner1ID: &p1.ID, Partner2ID: &p2.ID}))
}

func seedMedia(t *testing.T, e *failureEnv) *command.UploadMediaResult {
	t.Helper()
	person := seedPerson(t, e, "Ada")
	return must(e.handler.UploadMedia(context.Background(), command.UploadMediaInput{
		EntityType: "person", EntityID: person.ID, Title: "Portrait", MediaType: "photo", Filename: "portrait.jpg", FileData: createTestJPEG(),
	}))
}

func researchLogInput(subject uuid.UUID) command.CreateResearchLogInput {
	return command.CreateResearchLogInput{
		SubjectID: subject, SubjectType: "person", Repository: "County archive", SearchDescription: "Baptisms",
		Outcome: "not_found", SearchDate: time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
	}
}

// seedAnalysis creates a person and an analysis of their birth.
func seedAnalysis(t *testing.T, e *failureEnv) (*command.CreateEvidenceAnalysisResult, uuid.UUID) {
	t.Helper()
	person := seedPerson(t, e, "Ada")
	return must(e.handler.CreateEvidenceAnalysis(context.Background(), command.CreateEvidenceAnalysisInput{
		FactType: string(domain.FactPersonBirth), SubjectID: person.ID, Conclusion: "Born in 1850",
	})), person.ID
}

// seedBranchEdits creates two persons and a branch that edits both, so a
// merge replays two streams.
func seedBranchEdits(t *testing.T, e *failureEnv) *domain.Branch {
	t.Helper()
	ctx := context.Background()
	branch := must(e.handler.CreateBranch(ctx, "theory", ""))
	for _, given := range []string{"Ada", "Grace"} {
		person := seedPerson(t, e, given)
		must(e.handler.WithBranch(branch).UpdatePerson(ctx, command.UpdatePersonInput{
			ID: person.ID, Surname: command.Set("Byron"), Version: person.Version,
		}))
	}
	return branch
}

const failureGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Ada /Example/
0 @I2@ INDI
1 NAME Bob /Example/
0 @F1@ FAM
1 HUSB @I2@
1 WIFE @I1@
0 TRLR
`

// failureGedcomRecords is how many records failureGedcom holds.
const failureGedcomRecords = 3

// importFailure turns a bulk import's per-record report into the error the
// suite checks: ImportGedcom returns nil for a partial import and lists each
// failed record in Errors instead. It wraps failstoretest.ErrInjected when a
// reported failure carries it, and fails when a record is neither imported
// nor reported as failed.
func importFailure(result *command.ImportGedcomResult, records int) error {
	if got := result.PersonsImported + result.FamiliesImported + len(result.Errors); got < records {
		return fmt.Errorf("imported %d persons and %d families with %d failures, want all %d records accounted for",
			result.PersonsImported, result.FamiliesImported, len(result.Errors), records)
	}
	for _, msg := range result.Errors {
		if strings.Contains(msg, failstoretest.ErrInjected.Error()) {
			return fmt.Errorf("import reported %q: %w", msg, failstoretest.ErrInjected)
		}
	}
	return nil
}

// seedPlace returns two places that mainline records mention.
func seedPlace(t *testing.T, e *failureEnv) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	must(e.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", BirthPlace: "Köln, Germany"}))
	must(e.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Bob", BirthPlace: "Cologne, Germany"}))
	return repository.PlaceID("köln,germany"), repository.PlaceID("cologne,germany")
}

// failureCases is the table: one case per Handler method that appends.
func failureCases() map[string]failureCase {
	text := "Changed"
	return map[string]failureCase{
		// Persons, names and families.
		"CreatePerson": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Example"}))
			}
		},
		"AddRelative": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.AddRelative(ctx, command.AddRelativeInput{
					TargetPersonID:          p.ID,
					Relation:                command.RelativeSibling,
					Person:                  &command.CreatePersonInput{GivenName: "Bob", Surname: "Example"},
					ChildRelationType:       "biological",
					TargetChildRelationType: "biological",
					SharedParent:            &command.CreatePersonInput{GivenName: "Pat", Surname: "Example"},
				}))
			}
		},
		"UpdatePerson": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdatePerson(ctx, command.UpdatePersonInput{ID: p.ID, GivenName: &text, Version: p.Version}))
			}
		},
		"DeletePerson": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return e.handler.DeletePerson(ctx, command.DeletePersonInput{ID: p.ID, Version: p.Version})
			}
		},
		"RollbackPerson": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			must(e.handler.UpdatePerson(context.Background(), command.UpdatePersonInput{ID: p.ID, GivenName: &text, Version: p.Version}))
			return func(ctx context.Context) error { return ignoreResult(e.handler.RollbackPerson(ctx, p.ID, 1)) }
		},
		"MergePersons": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, b := seedPerson(t, e, "Ada"), seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.MergePersons(ctx, command.MergePersonsInput{
					SurvivorID: a.ID, MergedID: b.ID, SurvivorVersion: a.Version, MergedVersion: b.Version,
				}))
			}
		},
		"DismissDuplicate": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, b := seedPerson(t, e, "Ada"), seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return e.handler.DismissDuplicate(ctx, command.DismissDuplicateInput{Person1ID: a.ID, Person2ID: b.ID})
			}
		},
		"RestoreDuplicate": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, b := seedPerson(t, e, "Ada"), seedPerson(t, e, "Ada")
			mustDo(e.handler.DismissDuplicate(context.Background(), command.DismissDuplicateInput{Person1ID: a.ID, Person2ID: b.ID}))
			return func(ctx context.Context) error { return e.handler.RestoreDuplicate(ctx, a.ID, b.ID) }
		},
		"SetBrickWall": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error { return e.handler.SetBrickWall(ctx, p.ID, "No baptism found") }
		},
		"ResolveBrickWall": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			mustDo(e.handler.SetBrickWall(context.Background(), p.ID, "No baptism found"))
			return func(ctx context.Context) error { return e.handler.ResolveBrickWall(ctx, p.ID) }
		},
		"AddName": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.AddName(ctx, command.AddNameInput{PersonID: p.ID, GivenName: "Augusta", Surname: "Byron"}))
			}
		},
		"UpdateName": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			n := must(e.handler.AddName(context.Background(), command.AddNameInput{PersonID: p.ID, GivenName: "Augusta", Surname: "Byron"}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateName(ctx, command.UpdateNameInput{PersonID: p.ID, NameID: n.ID, GivenName: &text}))
			}
		},
		"DeleteName": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			n := must(e.handler.AddName(context.Background(), command.AddNameInput{PersonID: p.ID, GivenName: "Augusta", Surname: "Byron"}))
			return func(ctx context.Context) error {
				return e.handler.DeleteName(ctx, command.DeleteNameInput{PersonID: p.ID, NameID: n.ID})
			}
		},
		"CreateFamily": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p1, p2 := seedPerson(t, e, "Ada"), seedPerson(t, e, "Bob")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &p1.ID, Partner2ID: &p2.ID}))
			}
		},
		"UpdateFamily": func(t *testing.T, e *failureEnv) func(context.Context) error {
			f := seedFamily(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateFamily(ctx, command.UpdateFamilyInput{ID: f.ID, MarriageDate: command.Set("1 JAN 1870"), Version: f.Version}))
			}
		},
		"DeleteFamily": func(t *testing.T, e *failureEnv) func(context.Context) error {
			f := seedFamily(t, e)
			return func(ctx context.Context) error {
				return e.handler.DeleteFamily(ctx, command.DeleteFamilyInput{ID: f.ID, Version: f.Version})
			}
		},
		"RollbackFamily": func(t *testing.T, e *failureEnv) func(context.Context) error {
			f := seedFamily(t, e)
			must(e.handler.UpdateFamily(context.Background(), command.UpdateFamilyInput{ID: f.ID, MarriageDate: command.Set("1 JAN 1870"), Version: f.Version}))
			return func(ctx context.Context) error { return ignoreResult(e.handler.RollbackFamily(ctx, f.ID, 1)) }
		},
		"LinkChild": func(t *testing.T, e *failureEnv) func(context.Context) error {
			f, child := seedFamily(t, e), seedPerson(t, e, "Cal")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.LinkChild(ctx, command.LinkChildInput{FamilyID: f.ID, ChildID: child.ID}))
			}
		},
		"UnlinkChild": func(t *testing.T, e *failureEnv) func(context.Context) error {
			f, child := seedFamily(t, e), seedPerson(t, e, "Cal")
			must(e.handler.LinkChild(context.Background(), command.LinkChildInput{FamilyID: f.ID, ChildID: child.ID}))
			return func(ctx context.Context) error {
				return e.handler.UnlinkChild(ctx, command.UnlinkChildInput{FamilyID: f.ID, ChildID: child.ID})
			}
		},

		// Facts.
		"CreateLifeEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateLifeEvent(ctx, command.CreateLifeEventInput{PersonID: &p.ID, FactType: domain.FactPersonCensus, Date: "1850"}))
			}
		},
		"UpdateLifeEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			le := must(e.handler.CreateLifeEvent(context.Background(), command.CreateLifeEventInput{PersonID: &p.ID, FactType: domain.FactPersonCensus, Date: "1850"}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateLifeEvent(ctx, command.UpdateLifeEventInput{ID: le.ID, Place: command.Set("London"), Version: le.Version}))
			}
		},
		"DeleteLifeEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			le := must(e.handler.CreateLifeEvent(context.Background(), command.CreateLifeEventInput{PersonID: &p.ID, FactType: domain.FactPersonCensus, Date: "1850"}))
			return func(ctx context.Context) error { return e.handler.DeleteLifeEvent(ctx, le.ID, le.Version, "") }
		},
		"CreateAssociation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, b := seedPerson(t, e, "Ada"), seedPerson(t, e, "Bob")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateAssociation(ctx, command.CreateAssociationInput{PersonID: a.ID, AssociateID: b.ID, Role: "godparent"}))
			}
		},
		"UpdateAssociation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, b := seedPerson(t, e, "Ada"), seedPerson(t, e, "Bob")
			as := must(e.handler.CreateAssociation(context.Background(), command.CreateAssociationInput{PersonID: a.ID, AssociateID: b.ID, Role: "godparent"}))
			role := "witness"
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateAssociation(ctx, command.UpdateAssociationInput{ID: as.ID, Role: &role, Version: as.Version}))
			}
		},
		"DeleteAssociation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, b := seedPerson(t, e, "Ada"), seedPerson(t, e, "Bob")
			as := must(e.handler.CreateAssociation(context.Background(), command.CreateAssociationInput{PersonID: a.ID, AssociateID: b.ID, Role: "godparent"}))
			return func(ctx context.Context) error { return e.handler.DeleteAssociation(ctx, as.ID, as.Version, "") }
		},
		"CreateLDSOrdinance": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateLDSOrdinance(ctx, command.CreateLDSOrdinanceInput{Type: domain.LDSBaptism, PersonID: &p.ID}))
			}
		},
		"UpdateLDSOrdinance": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			o := must(e.handler.CreateLDSOrdinance(context.Background(), command.CreateLDSOrdinanceInput{Type: domain.LDSBaptism, PersonID: &p.ID}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateLDSOrdinance(ctx, command.UpdateLDSOrdinanceInput{ID: o.ID, Temple: command.Set("SLAKE"), Version: o.Version}))
			}
		},
		"DeleteLDSOrdinance": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			o := must(e.handler.CreateLDSOrdinance(context.Background(), command.CreateLDSOrdinanceInput{Type: domain.LDSBaptism, PersonID: &p.ID}))
			return func(ctx context.Context) error { return e.handler.DeleteLDSOrdinance(ctx, o.ID, o.Version, "") }
		},

		// Places.
		"UpdatePlace": func(t *testing.T, e *failureEnv) func(context.Context) error {
			koln, _ := seedPlace(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdatePlace(ctx, command.UpdatePlaceInput{ID: koln, Name: command.Set("Köln")}))
			}
		},
		"AliasPlace": func(t *testing.T, e *failureEnv) func(context.Context) error {
			koln, cologne := seedPlace(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.AliasPlace(ctx, command.AliasPlaceInput{ID: koln, TargetID: cologne}))
			}
		},
		"UnaliasPlace": func(t *testing.T, e *failureEnv) func(context.Context) error {
			koln, cologne := seedPlace(t, e)
			r := must(e.handler.AliasPlace(context.Background(), command.AliasPlaceInput{ID: koln, TargetID: cologne}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UnaliasPlace(ctx, command.UnaliasPlaceInput{ID: koln, Version: r.Version}))
			}
		},
		"DismissPlaceSuggestion": func(t *testing.T, e *failureEnv) func(context.Context) error {
			koln, cologne := seedPlace(t, e)
			return func(ctx context.Context) error {
				return e.handler.DismissPlaceSuggestion(ctx, command.DismissPlaceSuggestionInput{ID: koln, OtherID: cologne})
			}
		},

		// Sources, citations, repositories, notes, submitters.
		"CreateSource": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateSource(ctx, command.CreateSourceInput{SourceType: "book", Title: "Parish register"}))
			}
		},
		"UpdateSource": func(t *testing.T, e *failureEnv) func(context.Context) error {
			s := seedSource(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateSource(ctx, command.UpdateSourceInput{ID: s.ID, Title: &text, Version: s.Version}))
			}
		},
		"DeleteSource": func(t *testing.T, e *failureEnv) func(context.Context) error {
			s := seedSource(t, e)
			return func(ctx context.Context) error { return e.handler.DeleteSource(ctx, s.ID, s.Version, "") }
		},
		"RollbackSource": func(t *testing.T, e *failureEnv) func(context.Context) error {
			s := seedSource(t, e)
			must(e.handler.UpdateSource(context.Background(), command.UpdateSourceInput{ID: s.ID, Title: &text, Version: s.Version}))
			return func(ctx context.Context) error { return ignoreResult(e.handler.RollbackSource(ctx, s.ID, 1)) }
		},
		"CreateCitation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p, s := seedPerson(t, e, "Ada"), seedSource(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateCitation(ctx, command.CreateCitationInput{
					SourceID: s.ID, FactType: string(domain.FactPersonBirth), FactOwnerID: p.ID, Page: "12",
				}))
			}
		},
		"UpdateCitation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			c := seedCitation(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateCitation(ctx, command.UpdateCitationInput{ID: c.ID, Page: command.Set("13"), Version: c.Version}))
			}
		},
		"DeleteCitation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			c := seedCitation(t, e)
			return func(ctx context.Context) error { return e.handler.DeleteCitation(ctx, c.ID, c.Version, "") }
		},
		"RollbackCitation": func(t *testing.T, e *failureEnv) func(context.Context) error {
			c := seedCitation(t, e)
			must(e.handler.UpdateCitation(context.Background(), command.UpdateCitationInput{ID: c.ID, Page: command.Set("13"), Version: c.Version}))
			return func(ctx context.Context) error { return ignoreResult(e.handler.RollbackCitation(ctx, c.ID, 1)) }
		},
		"CreateRepository": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateRepository(ctx, command.CreateRepositoryInput{Name: "County archive"}))
			}
		},
		"UpdateRepository": func(t *testing.T, e *failureEnv) func(context.Context) error {
			r := must(e.handler.CreateRepository(context.Background(), command.CreateRepositoryInput{Name: "County archive"}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateRepository(ctx, command.UpdateRepositoryInput{ID: r.ID, Name: &text, Version: r.Version}))
			}
		},
		"DeleteRepository": func(t *testing.T, e *failureEnv) func(context.Context) error {
			r := must(e.handler.CreateRepository(context.Background(), command.CreateRepositoryInput{Name: "County archive"}))
			return func(ctx context.Context) error { return e.handler.DeleteRepository(ctx, r.ID, r.Version, "") }
		},
		"CreateNote": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateNote(ctx, command.CreateNoteInput{Text: "A note"}))
			}
		},
		"UpdateNote": func(t *testing.T, e *failureEnv) func(context.Context) error {
			n := must(e.handler.CreateNote(context.Background(), command.CreateNoteInput{Text: "A note"}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateNote(ctx, command.UpdateNoteInput{ID: n.ID, Text: &text, Version: n.Version}))
			}
		},
		"DeleteNote": func(t *testing.T, e *failureEnv) func(context.Context) error {
			n := must(e.handler.CreateNote(context.Background(), command.CreateNoteInput{Text: "A note"}))
			return func(ctx context.Context) error { return e.handler.DeleteNote(ctx, n.ID, n.Version, "") }
		},
		"CreateSubmitter": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateSubmitter(ctx, command.CreateSubmitterInput{Name: "Ada Example"}))
			}
		},
		"UpdateSubmitter": func(t *testing.T, e *failureEnv) func(context.Context) error {
			s := must(e.handler.CreateSubmitter(context.Background(), command.CreateSubmitterInput{Name: "Ada Example"}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateSubmitter(ctx, command.UpdateSubmitterInput{ID: s.ID, Name: &text, Version: s.Version}))
			}
		},
		"DeleteSubmitter": func(t *testing.T, e *failureEnv) func(context.Context) error {
			s := must(e.handler.CreateSubmitter(context.Background(), command.CreateSubmitterInput{Name: "Ada Example"}))
			return func(ctx context.Context) error { return e.handler.DeleteSubmitter(ctx, s.ID, s.Version, "") }
		},

		// Historical events (#1893).
		"CreateHistoricalEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster}))
			}
		},
		"UpdateHistoricalEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			h := must(e.handler.CreateHistoricalEvent(context.Background(), command.CreateHistoricalEventInput{Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{ID: h.ID, Name: &text, Version: h.Version}))
			}
		},
		"DeleteHistoricalEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			h := must(e.handler.CreateHistoricalEvent(context.Background(), command.CreateHistoricalEventInput{Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster}))
			return func(ctx context.Context) error { return e.handler.DeleteHistoricalEvent(ctx, h.ID, h.Version) }
		},
		"RollbackHistoricalEvent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			h := must(e.handler.CreateHistoricalEvent(context.Background(), command.CreateHistoricalEventInput{Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster}))
			must(e.handler.UpdateHistoricalEvent(context.Background(), command.UpdateHistoricalEventInput{ID: h.ID, Name: &text, Version: h.Version}))
			return func(ctx context.Context) error { return ignoreResult(e.handler.RollbackHistoricalEvent(ctx, h.ID, 1)) }
		},
		"SetBundledHistoricalEventHidden": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return e.handler.SetBundledHistoricalEventHidden(ctx, "wikidata:Q8676", true)
			}
		},

		// Media.
		"UploadMedia": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UploadMedia(ctx, command.UploadMediaInput{
					EntityType: "person", EntityID: p.ID, Title: "Portrait", MediaType: "photo", Filename: "portrait.jpg", FileData: createTestJPEG(),
				}))
			}
		},
		"AttachMediaContent": func(t *testing.T, e *failureEnv) func(context.Context) error {
			// A GEDCOM OBJE reference is an item with no content.
			must(e.handler.ImportGedcom(context.Background(), command.ImportGedcomInput{Reader: strings.NewReader(mediaReferenceGedcom)}))
			items, err := e.readStore.ListAllMedia(context.Background(), domain.MainBranchID)
			if err != nil || len(items) != 1 {
				t.Fatalf("seed: imported media = %d, %v; want one reference", len(items), err)
			}
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: items[0].ID, Filename: "portrait.jpg", FileData: createTestJPEG()}))
			}
		},
		"RegenerateSidewaysThumbnails": func(t *testing.T, e *failureEnv) func(context.Context) error {
			projector := repository.NewProjector(e.readStore, e.branchStore)
			for range 2 {
				photo := earlierUpload(t, uuid.New(), 64, 48, 6)
				if err := e.store.Append(context.Background(), photo.MediaID, "Media", []domain.Event{photo}, -1, repository.MainScope); err != nil {
					t.Fatal(err)
				}
				if err := projector.Project(context.Background(), photo, 1, domain.MainBranchID); err != nil {
					t.Fatal(err)
				}
			}
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.RegenerateSidewaysThumbnails(ctx))
			}
		},
		"UpdateMedia": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: m.ID, Title: &text, Version: m.Version}))
			}
		},
		"DeleteMedia": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			return func(ctx context.Context) error { return e.handler.DeleteMedia(ctx, m.ID, m.Version, "") }
		},
		"DeleteMediaEverywhere": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			return func(ctx context.Context) error { return e.handler.DeleteMediaEverywhere(ctx, m.ID, m.Version, "") }
		},
		"LinkMedia": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			p := seedPerson(t, e, "Bea")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.LinkMedia(ctx, command.LinkMediaInput{ID: m.ID, EntityType: "person", EntityID: p.ID}))
			}
		},
		"CreateMediaTag": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: m.ID, Left: 1, Top: 1}))
			}
		},
		"UpdateMediaTag": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			tag := must(e.handler.CreateMediaTag(context.Background(), command.CreateMediaTagInput{MediaID: m.ID, Left: 1, Top: 1}))
			left := 2
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateMediaTag(ctx, command.UpdateMediaTagInput{ID: tag.ID, Left: &left, Version: tag.Version}))
			}
		},
		"DeleteMediaTag": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			tag := must(e.handler.CreateMediaTag(context.Background(), command.CreateMediaTagInput{MediaID: m.ID, Left: 1, Top: 1}))
			return func(ctx context.Context) error { return e.handler.DeleteMediaTag(ctx, tag.ID, tag.Version, "") }
		},
		"RollbackMedia": func(t *testing.T, e *failureEnv) func(context.Context) error {
			m := seedMedia(t, e)
			must(e.handler.UpdateMedia(context.Background(), command.UpdateMediaInput{ID: m.ID, Title: &text, Version: m.Version}))
			return func(ctx context.Context) error { return ignoreResult(e.handler.RollbackMedia(ctx, m.ID, 1)) }
		},

		// GPS artifacts.
		"CreateEvidenceAnalysis": func(t *testing.T, e *failureEnv) func(context.Context) error {
			_, subject := seedAnalysis(t, e)
			return func(ctx context.Context) error {
				// Disagrees with the seeded analysis, so it also writes a conflict.
				return ignoreResult(e.handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
					FactType: string(domain.FactPersonBirth), SubjectID: subject, Conclusion: "Born in 1852",
				}))
			}
		},
		"UpdateEvidenceAnalysis": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, _ := seedAnalysis(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateEvidenceAnalysis(ctx, command.UpdateEvidenceAnalysisInput{ID: a.ID, Conclusion: &text, Version: a.Version}))
			}
		},
		"DeleteEvidenceAnalysis": func(t *testing.T, e *failureEnv) func(context.Context) error {
			a, _ := seedAnalysis(t, e)
			return func(ctx context.Context) error { return e.handler.DeleteEvidenceAnalysis(ctx, a.ID, a.Version, "") }
		},
		"ResolveEvidenceConflict": func(t *testing.T, e *failureEnv) func(context.Context) error {
			_, subject := seedAnalysis(t, e)
			ctx := context.Background()
			second := must(e.handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
				FactType: string(domain.FactPersonBirth), SubjectID: subject, Conclusion: "Born in 1852",
			}))
			if second.ConflictID == nil {
				t.Fatal("seed: disagreeing analyses recorded no conflict")
			}
			conflict := must(e.readStore.GetEvidenceConflict(ctx, domain.MainBranchID, *second.ConflictID))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.ResolveEvidenceConflict(ctx, conflict.ID, "The register is primary", conflict.Version))
			}
		},
		"CreateResearchLog": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateResearchLog(ctx, researchLogInput(p.ID)))
			}
		},
		"UpdateResearchLog": func(t *testing.T, e *failureEnv) func(context.Context) error {
			l := must(e.handler.CreateResearchLog(context.Background(), researchLogInput(seedPerson(t, e, "Ada").ID)))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateResearchLog(ctx, command.UpdateResearchLogInput{ID: l.ID, Notes: command.Set(text), Version: l.Version}))
			}
		},
		"DeleteResearchLog": func(t *testing.T, e *failureEnv) func(context.Context) error {
			l := must(e.handler.CreateResearchLog(context.Background(), researchLogInput(seedPerson(t, e, "Ada").ID)))
			return func(ctx context.Context) error { return e.handler.DeleteResearchLog(ctx, l.ID, l.Version, "") }
		},
		"CreateProofSummary": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateProofSummary(ctx, command.CreateProofSummaryInput{
					FactType: string(domain.FactPersonBirth), SubjectID: p.ID, Conclusion: "Born 1815", Argument: "Census",
				}))
			}
		},
		"UpdateProofSummary": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			s := must(e.handler.CreateProofSummary(context.Background(), command.CreateProofSummaryInput{
				FactType: string(domain.FactPersonBirth), SubjectID: p.ID, Conclusion: "Born 1815", Argument: "Census",
			}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateProofSummary(ctx, command.UpdateProofSummaryInput{ID: s.ID, Argument: &text, Version: s.Version}))
			}
		},
		"DeleteProofSummary": func(t *testing.T, e *failureEnv) func(context.Context) error {
			p := seedPerson(t, e, "Ada")
			s := must(e.handler.CreateProofSummary(context.Background(), command.CreateProofSummaryInput{
				FactType: string(domain.FactPersonBirth), SubjectID: p.ID, Conclusion: "Born 1815", Argument: "Census",
			}))
			return func(ctx context.Context) error { return e.handler.DeleteProofSummary(ctx, s.ID, s.Version, "") }
		},

		// Branches and snapshots.
		"CreateBranch": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error { return ignoreResult(e.handler.CreateBranch(ctx, "theory", "")) }
		},
		"CreateBranchWithResearch": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateBranchWithResearch(ctx, command.CreateBranchInput{
					Name: "theory", Research: domain.BranchResearch{Hypothesis: "Was Ada the daughter?"},
				}))
			}
		},
		"UpdateBranch": func(t *testing.T, e *failureEnv) func(context.Context) error {
			b := must(e.handler.CreateBranch(context.Background(), "theory", ""))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.UpdateBranch(ctx, command.UpdateBranchInput{BranchID: b.ID, Hypothesis: command.Set(text)}))
			}
		},
		"CloseBranch": func(t *testing.T, e *failureEnv) func(context.Context) error {
			b := must(e.handler.CreateBranch(context.Background(), "theory", ""))
			return func(ctx context.Context) error {
				return e.handler.CloseBranch(ctx, b.ID, domain.BranchOutcomeDisproved, "Other parents named")
			}
		},
		"DeleteBranch": func(t *testing.T, e *failureEnv) func(context.Context) error {
			b := must(e.handler.CreateBranch(context.Background(), "theory", ""))
			return func(ctx context.Context) error { return e.handler.DeleteBranch(ctx, b.ID) }
		},
		"PromoteBranchResearchLogs": func(t *testing.T, e *failureEnv) func(context.Context) error {
			ctx := context.Background()
			p := seedPerson(t, e, "Ada")
			b := must(e.handler.CreateBranch(ctx, "theory", ""))
			for range 2 {
				must(e.handler.WithBranch(b).CreateResearchLog(ctx, researchLogInput(p.ID)))
			}
			mustDo(e.handler.CloseBranch(ctx, b.ID, domain.BranchOutcomeDisproved, "Other parents named"))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.PromoteBranchResearchLogs(ctx, b.ID, nil))
			}
		},
		"MergeBranch": func(t *testing.T, e *failureEnv) func(context.Context) error {
			b := seedBranchEdits(t, e)
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: b.ID}))
			}
		},
		"ResumeMerge": func(t *testing.T, e *failureEnv) func(context.Context) error {
			b := seedBranchEdits(t, e)
			// Interrupt the merge after its claim (append 1), so resuming
			// replays both streams.
			e.store.FailAt(2)
			_, err := e.handler.MergeBranch(context.Background(), command.MergeBranchInput{BranchID: b.ID})
			e.store.FailAt(0)
			if !errors.Is(err, command.ErrMergePartiallyApplied) {
				t.Fatalf("seed: MergeBranch = %v, want a partially applied merge", err)
			}
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: b.ID}))
			}
		},
		"RevertMerge": func(t *testing.T, e *failureEnv) func(context.Context) error {
			b := seedBranchEdits(t, e)
			must(e.handler.WithBranch(b).CreatePerson(context.Background(), command.CreatePersonInput{GivenName: "Joan"}))
			must(e.handler.MergeBranch(context.Background(), command.MergeBranchInput{BranchID: b.ID}))
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.RevertMerge(ctx, command.RevertMergeInput{BranchID: b.ID}))
			}
		},
		"CreateSnapshot": func(t *testing.T, e *failureEnv) func(context.Context) error {
			seedPerson(t, e, "Ada")
			return func(ctx context.Context) error {
				return ignoreResult(e.handler.CreateSnapshot(ctx, "before cleanup", ""))
			}
		},
		"DeleteSnapshot": func(t *testing.T, e *failureEnv) func(context.Context) error {
			seedPerson(t, e, "Ada")
			s := must(e.handler.CreateSnapshot(context.Background(), "before cleanup", ""))
			return func(ctx context.Context) error { return e.handler.DeleteSnapshot(ctx, s.ID) }
		},

		// Import.
		"ImportGedcom": func(t *testing.T, e *failureEnv) func(context.Context) error {
			return func(ctx context.Context) error {
				result, err := e.handler.ImportGedcom(ctx, command.ImportGedcomInput{Reader: strings.NewReader(failureGedcom)})
				if err != nil {
					return err
				}
				return importFailure(result, failureGedcomRecords)
			}
		},
	}
}

const mediaReferenceGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Ada /Example/
1 OBJE @O1@
0 @O1@ OBJE
1 FILE portrait.jpg
2 FORM jpg
0 TRLR
`
