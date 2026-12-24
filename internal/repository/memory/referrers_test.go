package memory_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// lookupIDs are the ids a lookup is made by.
type lookupIDs struct {
	person, child, family, source, media, group, name uuid.UUID
}

// saveLookupRows saves a family with a child, and one row of every kind that
// refers to its people.
func saveLookupRows(t testing.TB, s *memory.ReadModelStore) lookupIDs {
	t.Helper()
	ctx, main := context.Background(), domain.MainBranchID
	ids := lookupIDs{uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	for _, err := range []error{
		s.SavePerson(ctx, main, &repository.PersonReadModel{ID: ids.person}),
		s.SavePerson(ctx, main, &repository.PersonReadModel{ID: ids.child}),
		s.SavePersonName(ctx, main, &repository.PersonNameReadModel{ID: ids.name, PersonID: ids.person}),
		s.SaveFamily(ctx, main, &repository.FamilyReadModel{ID: ids.family, Partner1ID: &ids.person}),
		s.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: ids.family, PersonID: ids.child}),
		s.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: ids.person}),
		s.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "family", OwnerID: ids.family}),
		s.SaveAttribute(ctx, main, &repository.AttributeReadModel{ID: uuid.New(), PersonID: ids.person}),
		s.SaveAssociation(ctx, main, &repository.AssociationReadModel{ID: uuid.New(), PersonID: ids.person, AssociateID: ids.child, FamilyID: &ids.family}),
		s.SaveCitation(ctx, main, &repository.CitationReadModel{ID: uuid.New(), SourceID: ids.source, FactOwnerID: ids.person, FactType: domain.FactPersonBirth}),
		s.SaveMedia(ctx, main, &repository.MediaReadModel{ID: ids.media, EntityType: "person", EntityID: ids.person, GroupID: &ids.group, ProfilePhoto: true, MimeType: "image/png"}),
		s.SaveMediaTag(ctx, main, &repository.MediaTagReadModel{ID: uuid.New(), MediaID: ids.media, PersonID: &ids.person}),
		s.SaveEvidenceAnalysis(ctx, main, &repository.EvidenceAnalysisReadModel{ID: uuid.New(), SubjectID: ids.person}),
		s.SaveEvidenceConflict(ctx, main, &repository.EvidenceConflictReadModel{ID: uuid.New(), SubjectID: ids.person}),
		s.SaveResearchLog(ctx, main, &repository.ResearchLogReadModel{ID: uuid.New(), SubjectID: ids.person, SubjectType: "person"}),
		s.SaveProofSummary(ctx, main, &repository.ProofSummaryReadModel{ID: uuid.New(), SubjectID: ids.person}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// found counts the rows of a lookup.
func found[T any](rows []T, err error) (int, error) { return len(rows), err }

// projectorLookups are the lookups by reference the projector makes of its
// store; each finds one row of saveLookupRows.
var projectorLookups = map[string]func(context.Context, *memory.ReadModelStore, lookupIDs) (int, error){
	"GetPersonName": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		n, err := s.GetPersonName(ctx, domain.MainBranchID, ids.name)
		if n == nil {
			return 0, err
		}
		return 1, err
	},
	"GetPersonNames": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetPersonNames(ctx, domain.MainBranchID, ids.person))
	},
	"GetFamiliesForPerson": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetFamiliesForPerson(ctx, domain.MainBranchID, ids.person))
	},
	"GetFamiliesForPersons": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetFamiliesForPersons(ctx, domain.MainBranchID, []uuid.UUID{ids.person}))
	},
	"GetChildFamilies": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetChildFamilies(ctx, domain.MainBranchID, ids.child))
	},
	"GetFamilyChildren": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetFamilyChildren(ctx, domain.MainBranchID, ids.family))
	},
	"ListEventsForPerson": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListEventsForPerson(ctx, domain.MainBranchID, ids.person))
	},
	"ListEventsForFamily": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListEventsForFamily(ctx, domain.MainBranchID, ids.family))
	},
	"ListAttributesForPerson": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListAttributesForPerson(ctx, domain.MainBranchID, ids.person))
	},
	"ListAssociationsForPerson": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListAssociationsForPerson(ctx, domain.MainBranchID, ids.child))
	},
	"ListAssociationsForFamily": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListAssociationsForFamily(ctx, domain.MainBranchID, ids.family))
	},
	"GetCitationsForPerson": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetCitationsForPerson(ctx, domain.MainBranchID, ids.person))
	},
	"GetCitationsForSource": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetCitationsForSource(ctx, domain.MainBranchID, ids.source))
	},
	"ListMediaForEntity": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		_, total, err := s.ListMediaForEntity(ctx, "person", ids.person, repository.ListOptions{})
		return total, err
	},
	"ListMediaInGroup": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListMediaInGroup(ctx, domain.MainBranchID, ids.group))
	},
	"ListProfilePhotos": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListProfilePhotos(ctx, domain.MainBranchID, []uuid.UUID{ids.person}))
	},
	"ListMediaTagsForMedia": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListMediaTagsForMedia(ctx, domain.MainBranchID, ids.media))
	},
	"ListMediaTagsForPerson": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.ListMediaTagsForPerson(ctx, domain.MainBranchID, ids.person))
	},
	"GetAnalysesBySubject": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetAnalysesBySubject(ctx, domain.MainBranchID, ids.person))
	},
	"GetConflictsForSubject": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetConflictsForSubject(ctx, domain.MainBranchID, ids.person))
	},
	"GetResearchLogsForSubject": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetResearchLogsForSubject(ctx, domain.MainBranchID, ids.person))
	},
	"GetProofSummariesBySubject": func(ctx context.Context, s *memory.ReadModelStore, ids lookupIDs) (int, error) {
		return found(s.GetProofSummariesBySubject(ctx, domain.MainBranchID, ids.person))
	},
}

// TestProjectorLookups_DoNotScan (#1613): a lookup the projector makes costs
// the same in a store of many records as in a store of few. Resolving every
// row of a table allocates in proportion to the table, so its allocations tell
// a scan from a lookup without timing anything.
func TestProjectorLookups_DoNotScan(t *testing.T) {
	ctx := context.Background()
	stores := map[int]*memory.ReadModelStore{}
	wanted := map[int]lookupIDs{}
	for _, others := range []int{0, 500} {
		s := memory.NewReadModelStore()
		wanted[others] = saveLookupRows(t, s)
		for range others {
			saveLookupRows(t, s)
		}
		stores[others] = s
	}
	for name, lookup := range projectorLookups {
		t.Run(name, func(t *testing.T) {
			allocs := map[int]float64{}
			for others, s := range stores {
				rows, err := lookup(ctx, s, wanted[others])
				if err != nil || rows != 1 {
					t.Fatalf("with %d other families: %d rows, %v; want 1", others, rows, err)
				}
				allocs[others] = testing.AllocsPerRun(20, func() { _, _ = lookup(ctx, s, wanted[others]) })
			}
			if allocs[500] > allocs[0]+2 {
				t.Errorf("allocations grew from %.0f to %.0f with 500 other families: the lookup reads every row", allocs[0], allocs[500])
			}
		})
	}
}

// TestReferrers_StaleHint: a row re-pointed or deleted since is not returned
// under its old reference, on main or through a branch.
func TestReferrers_StaleHint(t *testing.T) {
	ctx := context.Background()
	s := memory.NewReadModelStore()
	branch := domain.BranchID(uuid.New())
	oldOwner, newOwner := uuid.New(), uuid.New()
	attr := repository.AttributeReadModel{ID: uuid.New(), PersonID: oldOwner}
	count := func(b domain.BranchID, owner uuid.UUID) int {
		t.Helper()
		rows, err := s.ListAttributesForPerson(ctx, b, owner)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if err := s.SaveAttribute(ctx, domain.MainBranchID, &attr); err != nil {
		t.Fatal(err)
	}
	moved := attr
	moved.PersonID = newOwner
	if err := s.SaveAttribute(ctx, branch, &moved); err != nil {
		t.Fatal(err)
	}
	if o, n := count(branch, oldOwner), count(branch, newOwner); o != 0 || n != 1 {
		t.Errorf("on the branch: %d under the old owner, %d under the new; want 0 and 1", o, n)
	}
	if o, n := count(domain.MainBranchID, oldOwner), count(domain.MainBranchID, newOwner); o != 1 || n != 0 {
		t.Errorf("on main: %d under the old owner, %d under the new; want 1 and 0", o, n)
	}
	if err := s.DeleteAttribute(ctx, domain.MainBranchID, attr.ID); err != nil {
		t.Fatal(err)
	}
	if o := count(domain.MainBranchID, oldOwner); o != 0 {
		t.Errorf("on main after the delete: %d, want 0", o)
	}
}
