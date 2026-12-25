package repository_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// identifiers are the REFNs, UIDs and EXIDs of one person.
type identifiers struct {
	refs  []domain.ReferenceNumber
	uids  []string
	exids []domain.ExternalIdentifier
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
	got := identifiers{refs: person.ReferenceNumbers, uids: person.UIDs}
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
	failed  bool
}

var errInjectedSave = errors.New("injected save failure")

func (s *failSurvivorSaveStore) SavePerson(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel) error {
	if !s.failed && person.Version == s.version {
		s.failed = true
		return errInjectedSave
	}
	return s.ReadModelStore.SavePerson(ctx, branchID, person)
}

// TestProjector_PersonMerged_KeepsIdentifiers proves a person merge adds the
// merged person's REFNs, UIDs and EXIDs to the survivor's without duplicates
// (#1937): on main, on a branch, where main keeps both persons' own, and on a
// re-run after the last save failed, when the merged person is already gone.
func TestProjector_PersonMerged_KeepsIdentifiers(t *testing.T) {
	const ark = "http://www.familysearch.org/ark"
	full := identifiers{
		refs:  []domain.ReferenceNumber{{Value: "1", Type: "Card"}, {Value: "2"}},
		uids:  []string{"uid-a", "uid-b"},
		exids: []domain.ExternalIdentifier{{Value: "A-1", Type: ark}, {Value: "B-2"}},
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
				}, identifiers{
					refs:  []domain.ReferenceNumber{{Value: "1", Type: "Card"}, {Value: "2"}, {Value: "1"}, {Value: "3"}},
					uids:  []string{"uid-a", "uid-b", "uid-c"},
					exids: []domain.ExternalIdentifier{{Value: "A-1", Type: ark}, {Value: "B-2"}, {Value: "B-2", Type: ark}},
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
						store := &failSurvivorSaveStore{ReadModelStore: open(t), version: mergeVersion, failed: !scope.rerun}
						projector := repository.NewProjector(store, nil)

						create := func(surname string, ids identifiers) uuid.UUID {
							t.Helper()
							event := domain.NewPersonCreated(domain.NewPerson("John", surname))
							event.ReferenceNumbers, event.UIDs, event.ExternalIDs = ids.refs, ids.uids, ids.exids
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
