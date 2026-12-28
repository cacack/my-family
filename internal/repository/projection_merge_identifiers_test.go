package repository_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
)

// identifiers are the REFNs, UIDs, EXIDs and kept GEDCOM extensions of one
// person.
type identifiers struct {
	refs  []domain.ReferenceNumber
	uids  []string
	exids []domain.ExternalIdentifier
	exts  []domain.GedcomExtension
}

func personIdentifiers(t *testing.T, store repository.ReadModelStore, branchID domain.BranchID, id uuid.UUID) identifiers {
	t.Helper()
	person, err := store.GetPerson(context.Background(), branchID, id)
	if err != nil {
		t.Fatalf("GetPerson: %v", err)
	}
	if person == nil {
		t.Fatalf("person %s not found", id)
	}
	rows, err := store.GetPersonExternalIDs(context.Background(), branchID, id)
	if err != nil {
		t.Fatalf("GetPersonExternalIDs: %v", err)
	}
	got := identifiers{refs: person.ReferenceNumbers, uids: person.UIDs, exts: person.GedcomExtensions}
	for i, row := range rows {
		if row.Sequence != i {
			t.Errorf("external ID %d has sequence %d", i, row.Sequence)
		}
		got.exids = append(got.exids, domain.ExternalIdentifier{Value: row.Value, Type: row.Type})
	}
	return got
}

// failSurvivorSaveStore fails the save of a person at one version, once.
type failSurvivorSaveStore struct {
	repository.ReadModelStore
	version int64
	armed   bool
}

var errInjectedSave = errors.New("injected save failure")

func (s *failSurvivorSaveStore) SavePerson(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel) error {
	if s.armed && person.Version == s.version {
		s.armed = false
		return errInjectedSave
	}
	return s.ReadModelStore.SavePerson(ctx, branchID, person)
}

// TestProjector_PersonMerged_KeepsIdentifiers proves a person merge adds the
// merged person's REFNs, UIDs, EXIDs (#1937) and kept GEDCOM extensions (#2282)
// to the survivor's without duplicates: on main, on a branch, where main keeps both persons' own, and on a
// re-run after the last save failed, when the merged person is already gone.
func TestProjector_PersonMerged_KeepsIdentifiers(t *testing.T) {
	const ark = "http://www.familysearch.org/ark"
	ext := func(under, value string) domain.GedcomExtension {
		return domain.GedcomExtension{Under: under, Lines: []domain.GedcomLine{{Level: 1, Tag: "_MILT", Value: value}}}
	}
	full := identifiers{
		refs:  []domain.ReferenceNumber{{Value: "1", Type: "Card"}, {Value: "2"}},
		uids:  []string{"uid-a", "uid-b"},
		exids: []domain.ExternalIdentifier{{Value: "A-1", Type: ark}, {Value: "B-2"}},
		exts:  []domain.GedcomExtension{ext("", "a"), ext("BIRT", "b")},
	}
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name                   string
				survivor, merged, want identifiers
			}{
				{"overlapping", full, identifiers{
					// The same number under another TYPE is another REFN; the
					// EXIDs follow the same rule.
					refs:  []domain.ReferenceNumber{{Value: "2"}, {Value: "1"}, {Value: "3"}, {Value: "3"}},
					uids:  []string{"uid-b", "uid-c"},
					exids: []domain.ExternalIdentifier{{Value: "A-1", Type: ark}, {Value: "B-2", Type: ark}},
					// The same lines under another structure are another extension.
					exts: []domain.GedcomExtension{ext("", "b"), ext("", "a"), ext("", "c"), ext("", "c")},
				}, identifiers{
					refs:  []domain.ReferenceNumber{{Value: "1", Type: "Card"}, {Value: "2"}, {Value: "1"}, {Value: "3"}},
					uids:  []string{"uid-a", "uid-b", "uid-c"},
					exids: []domain.ExternalIdentifier{{Value: "A-1", Type: ark}, {Value: "B-2"}, {Value: "B-2", Type: ark}},
					exts:  []domain.GedcomExtension{ext("", "a"), ext("BIRT", "b"), ext("", "b"), ext("", "c")},
				}},
				{"survivor has none", identifiers{}, full, full},
				{"merged has none", full, identifiers{}, full},
				{"neither has any", identifiers{}, identifiers{}, identifiers{}},
			} {
				for _, scope := range []struct {
					name     string
					branchID domain.BranchID
					rerun    bool
				}{
					{name: "on main", branchID: domain.MainBranchID},
					{name: "on a branch", branchID: domain.BranchID(uuid.New())},
					{name: "re-run on main", branchID: domain.MainBranchID, rerun: true},
					{name: "re-run on a branch", branchID: domain.BranchID(uuid.New()), rerun: true},
				} {
					t.Run(tc.name+" "+scope.name, func(t *testing.T) {
						ctx := context.Background()
						const mergeVersion = 2
						store := &failSurvivorSaveStore{ReadModelStore: open(t), version: mergeVersion, armed: scope.rerun}
						projector := repository.NewProjector(store, nil)

						create := func(surname string, ids identifiers) uuid.UUID {
							t.Helper()
							event := domain.NewPersonCreated(domain.NewPerson("John", surname))
							event.ReferenceNumbers, event.UIDs, event.ExternalIDs = ids.refs, ids.uids, ids.exids
							event.GedcomExtensions = ids.exts
							if err := projector.Project(ctx, event, 1, domain.MainBranchID); err != nil {
								t.Fatalf("Project PersonCreated: %v", err)
							}
							return event.PersonID
						}
						survivorID, mergedID := create("Doe", tc.survivor), create("Roe", tc.merged)

						merge := domain.NewPersonMerged(survivorID, mergedID, map[string]any{}, map[string]any{}, nil, nil, nil, nil, nil)
						if scope.rerun {
							if err := projector.Project(ctx, merge, mergeVersion, scope.branchID); !errors.Is(err, errInjectedSave) {
								t.Fatalf("first run: error = %v, want the injected failure", err)
							}
							stored, err := store.GetPerson(ctx, scope.branchID, survivorID)
							if err != nil || stored == nil {
								t.Fatalf("survivor after the failed run = %v, %v", stored, err)
							}
							if stored.Version != 1 {
								t.Errorf("survivor version after the failed run = %d, want 1, which reads as behind", stored.Version)
							}
						}
						if err := projector.Project(ctx, merge, mergeVersion, scope.branchID); err != nil {
							t.Fatalf("Project PersonMerged: %v", err)
						}

						if got := personIdentifiers(t, store, scope.branchID, survivorID); !reflect.DeepEqual(got, tc.want) {
							t.Errorf("survivor's identifiers = %+v, want %+v", got, tc.want)
						}
						if !scope.branchID.IsMain() {
							if got := personIdentifiers(t, store, domain.MainBranchID, survivorID); !reflect.DeepEqual(got, tc.survivor) {
								t.Errorf("main's survivor = %+v, want its own %+v", got, tc.survivor)
							}
							if got := personIdentifiers(t, store, domain.MainBranchID, mergedID); !reflect.DeepEqual(got, tc.merged) {
								t.Errorf("main's merged person = %+v, want its own %+v", got, tc.merged)
							}
						}
					})
				}
			}
		})
	}
}

// survivorAtEXIDsStore records the private mark on a person's row when their
// EXIDs are replaced.
type survivorAtEXIDsStore struct {
	repository.ReadModelStore
	marks map[uuid.UUID]domain.Restriction
}

func (s *survivorAtEXIDsStore) ReplacePersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, ids []repository.PersonExternalIDReadModel) error {
	if row, err := s.GetPerson(ctx, branchID, personID); err == nil && row != nil {
		s.marks[personID] = row.Restriction
	}
	return s.ReadModelStore.ReplacePersonExternalIDs(ctx, branchID, personID, ids)
}

// TestProjector_PersonMerged_IdentifiersArriveProtected proves the merged
// person's identifiers are never on a survivor without the private mark the
// merge gives them, even when the merge fails before its last save (#1937).
func TestProjector_PersonMerged_IdentifiersArriveProtected(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			seen := &survivorAtEXIDsStore{ReadModelStore: open(t), marks: map[uuid.UUID]domain.Restriction{}}
			store := &failSurvivorSaveStore{ReadModelStore: seen, version: 2, armed: true}
			projector := repository.NewProjector(store, nil)

			survivor := domain.NewPersonCreated(domain.NewPerson("John", "Doe"))
			merged := domain.NewPersonCreated(domain.NewPerson("John", "Roe"))
			merged.Restriction = domain.RestrictionConfidential
			merged.UIDs = []string{"uid"}
			merged.ExternalIDs = []domain.ExternalIdentifier{{Value: "A-1"}}
			for _, e := range []domain.PersonCreated{survivor, merged} {
				if err := projector.Project(ctx, e, 1, domain.MainBranchID); err != nil {
					t.Fatalf("Project PersonCreated: %v", err)
				}
			}

			merge := domain.NewPersonMerged(survivor.PersonID, merged.PersonID, map[string]any{},
				map[string]any{"restriction": string(domain.RestrictionConfidential)}, nil, nil, nil, nil, nil)
			if err := projector.Project(ctx, merge, 2, domain.MainBranchID); !errors.Is(err, errInjectedSave) {
				t.Fatalf("error = %v, want the injected failure", err)
			}
			if got := seen.marks[survivor.PersonID]; !got.IsPrivate() {
				t.Errorf("survivor's mark when the EXIDs arrive = %q, want private", got)
			}
			row, err := store.GetPerson(ctx, domain.MainBranchID, survivor.PersonID)
			if err != nil || row == nil {
				t.Fatalf("survivor = %v, %v", row, err)
			}
			if len(row.UIDs) != 1 || !row.Restriction.IsPrivate() {
				t.Errorf("survivor after the failed merge has UIDs %q and mark %q, want the UID and private", row.UIDs, row.Restriction)
			}
		})
	}
}

// appendProjected logs events on a person's stream after version and projects
// them, as a command does.
func appendProjected(t *testing.T, st *storage.Stores, id uuid.UUID, version int64, events ...domain.Event) {
	t.Helper()
	ctx := context.Background()
	expected := version
	if expected == 0 {
		expected = -1
	}
	mustRebuildSetup(t, st.Events.Append(ctx, id, "person", events, expected, repository.MainScope))
	projector := repository.NewProjector(st.ReadModel, nil)
	for i, e := range events {
		mustRebuildSetup(t, projector.Project(ctx, e, version+int64(i)+1, domain.MainBranchID))
	}
}

// TestRebuildReadModel_MergedExternalIDs proves the EXIDs a person merge added
// to its survivor count as logged, so a backup is not refused and a rebuild
// logs nothing, while an EXID of the survivor that no event carries is still
// backfilled beside them (#1937).
func TestRebuildReadModel_MergedExternalIDs(t *testing.T) {
	exid := func(value string) domain.ExternalIdentifier {
		return domain.ExternalIdentifier{Value: value, Type: "urn:x"}
	}
	merge := func(survivorID, mergedID uuid.UUID) domain.Event {
		return domain.NewPersonMerged(survivorID, mergedID, map[string]any{}, map[string]any{}, nil, nil, nil, nil, nil)
	}
	for _, tc := range []struct {
		name string
		// chained merges a third person into the merged one first.
		chained bool
		// row is what the survivor's row holds before the rebuild, if not
		// what the merge left there.
		row        []domain.ExternalIdentifier
		backfilled int
		want       []domain.ExternalIdentifier
	}{
		{name: "merged EXID", want: []domain.ExternalIdentifier{exid("M")}},
		{name: "chained merge", chained: true, want: []domain.ExternalIdentifier{exid("M"), exid("C")}},
		{name: "survivor's own is unlogged", row: []domain.ExternalIdentifier{exid("S"), exid("M")}, backfilled: 1,
			want: []domain.ExternalIdentifier{exid("S"), exid("M")}},
		// The read model of schema 7 has only the survivor's own.
		{name: "survivor's own is unlogged, row built before #1937", row: []domain.ExternalIdentifier{exid("S")}, backfilled: 1,
			want: []domain.ExternalIdentifier{exid("S"), exid("M")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachRebuildBackend(t, func(t *testing.T, st *storage.Stores) {
				ctx := context.Background()
				create := func(surname string, ids ...domain.ExternalIdentifier) uuid.UUID {
					t.Helper()
					event := domain.NewPersonCreated(domain.NewPerson("John", surname))
					event.ExternalIDs = ids
					appendProjected(t, st, event.PersonID, 0, event)
					return event.PersonID
				}
				survivorID, mergedID := create("Doe"), create("Roe", exid("M"))
				if tc.chained {
					appendProjected(t, st, mergedID, 1, merge(mergedID, create("Poe", exid("C"))))
				}
				appendProjected(t, st, survivorID, 1, merge(survivorID, mergedID))
				if tc.row != nil {
					rows := make([]repository.PersonExternalIDReadModel, len(tc.row))
					for i, x := range tc.row {
						rows[i] = repository.PersonExternalIDReadModel{PersonID: survivorID, Sequence: i, Value: x.Value, Type: x.Type}
					}
					mustRebuildSetup(t, st.ReadModel.ReplacePersonExternalIDs(ctx, domain.MainBranchID, survivorID, rows))
				}

				pending, err := repository.PendingBackfills(ctx, st.Events, st.ReadModel, st.Branches, st.Snapshots)
				if err != nil || pending.Len() != tc.backfilled {
					t.Errorf("pending = %+v, %v; want %d", pending, err, tc.backfilled)
				}
				for i, want := range []int{tc.backfilled, 0} {
					result, err := repository.RebuildReadModel(ctx, st.Events, st.ReadModel, st.Branches, st.Snapshots)
					if err != nil || result.Backfilled != want || result.DroppedImported != 0 {
						t.Errorf("rebuild %d = %+v, %v; want %d backfilled, none dropped", i+1, result, err, want)
					}
					if got := personIdentifiers(t, st.ReadModel, domain.MainBranchID, survivorID).exids; !reflect.DeepEqual(got, tc.want) {
						t.Errorf("survivor's EXIDs after rebuild %d = %+v, want %+v", i+1, got, tc.want)
					}
				}
			})
		})
	}
}
