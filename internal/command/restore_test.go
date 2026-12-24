package command_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// restoreStore is a memory event store that counts multi-stream appends and
// runs beforeAppend, once, ahead of the next one.
type restoreStore struct {
	*memory.EventStore
	appends      int
	beforeAppend func()
}

func (s *restoreStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	s.appends++
	if before := s.beforeAppend; before != nil {
		s.beforeAppend = nil
		before()
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// restoreFixture writes a tree on main event by event, so a test can reach
// states the commands refuse to make but a replayed merge does.
type restoreFixture struct {
	t      *testing.T
	events *restoreStore
	read   *memory.ReadModelStore
	h      *command.Handler
}

func newRestoreFixture(t *testing.T) *restoreFixture {
	f := &restoreFixture{t: t, events: &restoreStore{EventStore: memory.NewEventStore()}, read: memory.NewReadModelStore()}
	f.h = command.NewHandler(f.events, f.read)
	return f
}

func (f *restoreFixture) write(streamType string, events ...domain.Event) uuid.UUID {
	f.t.Helper()
	ctx := context.Background()
	projector := repository.NewProjector(f.read, nil)
	id := events[0].AggregateID()
	for _, event := range events {
		version := f.version(id)
		if err := f.events.Append(ctx, id, streamType, []domain.Event{event}, -1, repository.MainScope); err != nil {
			f.t.Fatalf("append %s: %v", event.EventType(), err)
		}
		if err := projector.Project(ctx, event, version+1, domain.MainBranchID); err != nil {
			f.t.Fatalf("project %s: %v", event.EventType(), err)
		}
	}
	return id
}

func (f *restoreFixture) version(id uuid.UUID) int64 {
	f.t.Helper()
	version, err := f.events.GetStreamVersion(context.Background(), id, domain.MainBranchID)
	if err != nil {
		f.t.Fatal(err)
	}
	return version
}

func (f *restoreFixture) head() int {
	f.t.Helper()
	all, err := f.events.ReadAll(context.Background(), 0, 1000)
	if err != nil {
		f.t.Fatal(err)
	}
	return len(all)
}

func (f *restoreFixture) person(given string) uuid.UUID {
	f.t.Helper()
	return f.write("Person", domain.NewPersonCreated(domain.NewPerson(given, "Sample")))
}

func (f *restoreFixture) family(partner1, partner2 *uuid.UUID, children ...uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := f.write("Family", domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: partner1, Partner2ID: partner2})
	for _, child := range children {
		f.write("Family", domain.ChildLinkedToFamily{BaseEvent: domain.NewBaseEvent(), FamilyID: id, PersonID: child, RelationshipType: domain.ChildBiological})
	}
	return id
}

func (f *restoreFixture) source(title string) uuid.UUID {
	f.t.Helper()
	return f.write("Source", domain.SourceCreated{BaseEvent: domain.NewBaseEvent(), SourceID: uuid.New(), SourceType: domain.SourceBook, Title: title})
}

func (f *restoreFixture) citation(source, owner uuid.UUID, fact *uuid.UUID) uuid.UUID {
	f.t.Helper()
	return f.write("Citation", domain.CitationCreated{BaseEvent: domain.NewBaseEvent(), CitationID: uuid.New(), SourceID: source,
		FactType: domain.FactPersonBirth, FactOwnerID: owner, FactID: fact})
}

// merge folds merged into survivor.
func (f *restoreFixture) merge(survivor, merged uuid.UUID) {
	f.t.Helper()
	f.write("Person", domain.NewPersonMerged(survivor, merged, nil, nil, nil, nil, nil, nil, nil))
}

func (f *restoreFixture) association(person, associate uuid.UUID) uuid.UUID {
	f.t.Helper()
	return f.write("Association", domain.AssociationCreated{BaseEvent: domain.NewBaseEvent(), AssociationID: uuid.New(), PersonID: person, AssociateID: associate, Role: "friend"})
}

// refused checks that a restore was refused for the missing record, named, and
// wrote nothing.
func (f *restoreFixture) refused(restore func() (*command.RollbackResult, error), want ...string) {
	f.t.Helper()
	head := f.head()
	_, err := restore()
	var missing *command.RestoreReferenceError
	if !errors.As(err, &missing) {
		f.t.Fatalf("err = %v, want a RestoreReferenceError", err)
	}
	for _, text := range want {
		if !strings.Contains(err.Error(), text) {
			f.t.Errorf("err = %q, want it to name %q", err, text)
		}
	}
	if got := f.head(); got != head {
		f.t.Errorf("the refused restore wrote %d events", got-head)
	}
}

// restored checks that a restore succeeded and left out exactly the records in
// want, by entity type.
func (f *restoreFixture) restored(result *command.RollbackResult, err error, want ...string) {
	f.t.Helper()
	if err != nil {
		f.t.Fatalf("restore: %v", err)
	}
	var got []string
	for _, n := range result.NotRestored {
		if n.EntityID == uuid.Nil || n.Reason == "" {
			f.t.Errorf("unexplained NotRestored: %+v", n)
		}
		got = append(got, n.EntityType)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("not restored = %+v, want %v", result.NotRestored, want)
	}
}

func TestRestoreCitation_RefusesAMissingReference(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (f *restoreFixture, source, owner, fact, citation uuid.UUID) {
		f = newRestoreFixture(t)
		source, owner = f.source("Register"), f.person("Avery")
		fact = f.write("LifeEvent", domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &owner, FactType: domain.FactPersonResidence})
		citation = f.citation(source, owner, &fact)
		f.write("Citation", domain.NewCitationDeleted(citation, ""))
		return f, source, owner, fact, citation
	}
	restore := func(f *restoreFixture, id uuid.UUID) func() (*command.RollbackResult, error) {
		return func() (*command.RollbackResult, error) { return f.h.RollbackCitation(ctx, id, 1) }
	}

	t.Run("source", func(t *testing.T) {
		f, source, _, _, citation := setup(t)
		f.write("Source", domain.NewSourceDeleted(source, ""))
		f.refused(restore(f, citation), "cannot restore the citation", `source "Register"`, source.String())

		// With the source back, so is the citation.
		if _, err := f.h.RollbackSource(ctx, source, 1); err != nil {
			t.Fatal(err)
		}
		result, err := restore(f, citation)()
		f.restored(result, err)
	})
	t.Run("owner", func(t *testing.T) {
		f, _, owner, _, citation := setup(t)
		f.write("Person", domain.NewPersonDeleted(owner, ""))
		f.refused(restore(f, citation), `person "Avery Sample"`, owner.String())
	})
	t.Run("fact", func(t *testing.T) {
		f, _, _, fact, citation := setup(t)
		f.write("LifeEvent", domain.NewLifeEventDeleted(fact, ""))
		f.refused(restore(f, citation), "fact", fact.String())
	})
	t.Run("family owner", func(t *testing.T) {
		f, source, owner, _, _ := setup(t)
		family := f.family(&owner, nil)
		citation := f.citation(source, family, nil)
		f.write("Citation", domain.NewCitationDeleted(citation, ""))
		result, err := restore(f, citation)()
		f.restored(result, err)
		f.write("Citation", domain.NewCitationDeleted(citation, ""))
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		f.refused(restore(f, citation), "family", family.String())
	})
	t.Run("the version asked for", func(t *testing.T) {
		f, _, owner, _, _ := setup(t)
		gone, kept := f.source("Gone"), f.source("Kept")
		citation := f.citation(gone, owner, nil)
		f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"source_id": kept.String()}), domain.NewCitationDeleted(citation, ""))
		f.write("Source", domain.NewSourceDeleted(gone, ""))
		f.refused(restore(f, citation), `source "Gone"`)
		result, err := f.h.RollbackCitation(ctx, citation, 2)
		f.restored(result, err)
	})
	t.Run("an owner merged into another", func(t *testing.T) {
		f, _, owner, _, citation := setup(t)
		survivor := f.person("Survivor")
		f.merge(survivor, owner)
		result, err := restore(f, citation)()
		f.restored(result, err)
		row, err := f.read.GetCitation(ctx, domain.MainBranchID, citation)
		if err != nil || row == nil || row.FactOwnerID != survivor {
			t.Errorf("citation = %+v, %v, want it on the survivor", row, err)
		}
	})
	t.Run("a fact on the owner's own record", func(t *testing.T) {
		f, source, owner, _, _ := setup(t)
		citation := f.citation(source, owner, &owner)
		f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"fact_owner_id": owner.String(), "fact_id": nil}),
			domain.NewCitationDeleted(citation, ""))
		survivor := f.person("Survivor")
		f.merge(survivor, owner)
		result, err := restore(f, citation)()
		f.restored(result, err)
		row, err := f.read.GetCitation(ctx, domain.MainBranchID, citation)
		if err != nil || row == nil || row.FactOwnerID != survivor || row.FactID == nil || *row.FactID != survivor {
			t.Errorf("citation = %+v, %v, want its owner and fact to be the survivor", row, err)
		}
	})
}

func TestRestoreSource_RefusesAMissingRepository(t *testing.T) {
	ctx := context.Background()
	f := newRestoreFixture(t)
	repo := f.write("Repository", domain.RepositoryCreated{BaseEvent: domain.NewBaseEvent(), RepositoryID: uuid.New(), Name: "Archive"})
	source := f.write("Source", domain.SourceCreated{BaseEvent: domain.NewBaseEvent(), SourceID: uuid.New(), SourceType: domain.SourceBook, Title: "Register", RepositoryID: &repo})
	f.write("Source", domain.NewSourceDeleted(source, ""))
	restore := func() (*command.RollbackResult, error) { return f.h.RollbackSource(ctx, source, 1) }
	result, err := restore()
	f.restored(result, err)

	f.write("Source", domain.NewSourceDeleted(source, ""))
	f.write("Repository", domain.NewRepositoryDeleted(repo, ""))
	f.refused(restore, "cannot restore the source", `repository "Archive"`, repo.String())
}

// TestRollback_AfterARestoreFollowsMerges (#1613): a restore writes the merge
// survivor on the record's own stream, so the versions before it name someone
// who is gone. An ordinary rollback to one of them must not bring them back.
func TestRollback_AfterARestoreFollowsMerges(t *testing.T) {
	ctx := context.Background()

	t.Run("citation", func(t *testing.T) {
		f := newRestoreFixture(t)
		owner, survivor := f.person("Avery"), f.person("Survivor")
		citation := f.citation(f.source("Register"), owner, &owner)
		f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"page": "12"}))
		f.merge(survivor, owner)
		f.write("Citation", domain.NewCitationDeleted(citation, ""))
		result, err := f.h.RollbackCitation(ctx, citation, 2)
		f.restored(result, err)

		result, err = f.h.RollbackCitation(ctx, citation, 1)
		f.restored(result, err)
		if _, ok := result.Changes["page"]; !ok || len(result.Changes) != 1 {
			t.Errorf("changes = %v, want only the page", result.Changes)
		}
		row, err := f.read.GetCitation(ctx, domain.MainBranchID, citation)
		if err != nil || row == nil || row.FactOwnerID != survivor || row.FactID == nil || *row.FactID != survivor || row.Page != "" {
			t.Errorf("citation = %+v, %v, want version 1 on the survivor", row, err)
		}
	})
	t.Run("family", func(t *testing.T) {
		f := newRestoreFixture(t)
		partner, survivor := f.person("Ann"), f.person("Survivor")
		family := f.family(&partner, nil)
		f.merge(survivor, partner)
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		result, err := f.h.RollbackFamily(ctx, family, 1)
		f.restored(result, err)

		version := f.version(family)
		result, err = f.h.RollbackFamily(ctx, family, 1)
		f.restored(result, err)
		if len(result.Changes) != 0 || f.version(family) != version {
			t.Errorf("changes = %v at version %d, want nothing to roll back", result.Changes, f.version(family))
		}
		row, err := f.read.GetFamily(ctx, domain.MainBranchID, family)
		if err != nil || row == nil || row.Partner1ID == nil || *row.Partner1ID != survivor {
			t.Errorf("family = %+v, %v, want the survivor", row, err)
		}
	})
	t.Run("an old partner merged into the other", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, b := f.person("Ann"), f.person("Ben")
		family := f.family(&a, nil)
		f.write("Family", domain.NewFamilyUpdated(family, map[string]any{"partner1_id": nil, "partner2_id": b.String()}))
		f.write("Family", domain.NewFamilyUpdated(family, map[string]any{"partner1_id": a.String()}), domain.NewFamilyUpdated(family, map[string]any{"partner1_id": nil}))
		f.merge(b, a)
		if _, err := f.h.RollbackFamily(ctx, family, 3); !errors.Is(err, command.ErrRestorePartnersMerged) {
			t.Errorf("err = %v, want ErrRestorePartnersMerged", err)
		}
	})
	t.Run("a record gone since", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, b := f.person("Ann"), f.person("Ben")
		family := f.family(&a, nil)
		f.write("Family", domain.NewFamilyUpdated(family, map[string]any{"partner1_id": b.String()}))
		gone, kept := f.source("Gone"), f.source("Kept")
		citation := f.citation(gone, a, nil)
		f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"source_id": kept.String(), "fact_owner_id": b.String()}))
		f.write("Person", domain.NewPersonDeleted(a, ""))
		f.refused(func() (*command.RollbackResult, error) { return f.h.RollbackFamily(ctx, family, 1) }, `person "Ann Sample"`)
		f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"source_id": gone.String()}), domain.NewCitationUpdated(citation, map[string]any{"source_id": kept.String()}))
		f.refused(func() (*command.RollbackResult, error) { return f.h.RollbackCitation(ctx, citation, 1) }, `person "Ann Sample"`)
		f.write("Source", domain.NewSourceDeleted(gone, ""))
		f.refused(func() (*command.RollbackResult, error) { return f.h.RollbackCitation(ctx, citation, 3) }, `source "Gone"`)
	})
	t.Run("an owner gone that the rollback leaves alone", func(t *testing.T) {
		f := newRestoreFixture(t)
		owner := f.person("Avery")
		citation := f.citation(f.source("Register"), owner, nil)
		f.write("Citation", domain.NewCitationUpdated(citation, map[string]any{"page": "12"}))
		f.write("Person", domain.NewPersonDeleted(owner, ""))
		result, err := f.h.RollbackCitation(ctx, citation, 1)
		f.restored(result, err)
	})
}

func TestRestoreFamily_References(t *testing.T) {
	ctx := context.Background()
	restore := func(f *restoreFixture, id uuid.UUID) func() (*command.RollbackResult, error) {
		return func() (*command.RollbackResult, error) { return f.h.RollbackFamily(ctx, id, 1) }
	}

	t.Run("partner deleted", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, b := f.person("Ann"), f.person("Ben")
		family := f.family(&a, &b)
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		f.write("Person", domain.NewPersonDeleted(b, ""))
		f.refused(restore(f, family), "cannot restore the family", `person "Ben Sample"`)
	})
	t.Run("child deleted", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, c := f.person("Ann"), f.person("Cleo")
		family := f.family(&a, nil, c)
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		f.write("Person", domain.NewPersonDeleted(c, ""))
		f.refused(restore(f, family), `person "Cleo Sample"`)
	})
	t.Run("partner of the version asked for deleted", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, b := f.person("Ann"), f.person("Ben")
		family := f.family(&a, nil)
		f.write("Family", domain.NewFamilyUpdated(family, map[string]any{"partner1_id": b.String()}), domain.NewFamilyDeleted(family, ""))
		f.write("Person", domain.NewPersonDeleted(a, ""))
		f.refused(restore(f, family), `person "Ann Sample"`)
	})
	t.Run("partners merged into one", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, b := f.person("Ann"), f.person("Anne")
		family := f.family(&a, &b)
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		f.merge(a, b)
		if _, err := restore(f, family)(); !errors.Is(err, command.ErrRestorePartnersMerged) {
			t.Errorf("err = %v, want ErrRestorePartnersMerged", err)
		}
	})
	t.Run("partner and child merged into others", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, b, c, d := f.person("Ann"), f.person("Ben"), f.person("Cleo"), f.person("Cleo")
		family := f.family(&a, nil, c, d)
		f.write("Family", domain.NewFamilyUpdated(family, map[string]any{"partner1_id": nil}), domain.NewFamilyDeleted(family, ""))
		f.merge(b, a)
		f.merge(d, c)
		result, err := restore(f, family)()
		f.restored(result, err)
		row, err := f.read.GetFamily(ctx, domain.MainBranchID, family)
		if err != nil || row == nil || row.Partner1ID == nil || *row.Partner1ID != b {
			t.Errorf("family = %+v, %v, want the partner's survivor", row, err)
		}
		children, err := f.read.GetFamilyChildren(ctx, domain.MainBranchID, family)
		if err != nil || len(children) != 1 || children[0].PersonID != d {
			t.Errorf("children = %+v, %v, want the survivor once", children, err)
		}
	})
	t.Run("a child who is now an ancestor", func(t *testing.T) {
		f := newRestoreFixture(t)
		a, c := f.person("Ann"), f.person("Cleo")
		family := f.family(&a, nil, c)
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		f.family(&c, nil, a)
		if _, err := restore(f, family)(); !errors.Is(err, command.ErrCircularAncestry) {
			t.Errorf("err = %v, want ErrCircularAncestry", err)
		}
	})
}

// TestRestorePerson_LeavesOutWhatIsGone: a record that went with the person
// and now hangs on nothing stays gone, and the result names it.
func TestRestorePerson_LeavesOutWhatIsGone(t *testing.T) {
	ctx := context.Background()

	t.Run("the other person, the family and a tag's face", func(t *testing.T) {
		f := newRestoreFixture(t)
		person, friend, parent := f.person("Avery"), f.person("Friend"), f.person("Parent")
		f.association(person, friend)
		family := f.family(&parent, nil, person)
		photo := f.write("Media", domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), EntityType: "person", EntityID: person, Title: "Portrait", MimeType: "image/png"})
		tag := f.write("MediaTag", domain.MediaTagCreated{BaseEvent: domain.NewBaseEvent(), TagID: uuid.New(), MediaID: photo, PersonID: &friend})
		f.write("Person", domain.NewPersonDeleted(person, ""))
		f.write("Person", domain.NewPersonDeleted(friend, ""))
		f.write("Family", domain.NewFamilyDeleted(family, ""))

		result, err := f.h.RollbackPerson(ctx, person, 1)
		f.restored(result, err, "association", "family")
		row, err := f.read.GetMediaTag(ctx, domain.MainBranchID, tag)
		if err != nil || row == nil || row.PersonID != nil {
			t.Errorf("tag = %+v, %v, want an unknown face", row, err)
		}
	})
	t.Run("two people merged into one", func(t *testing.T) {
		f := newRestoreFixture(t)
		person, friend := f.person("Avery"), f.person("Friend")
		family := f.family(&person, nil)
		witnessed := f.write("Association", domain.AssociationCreated{BaseEvent: domain.NewBaseEvent(), AssociationID: uuid.New(), FamilyID: &family, AssociateID: friend, Role: "witness"})
		f.write("Person", domain.NewPersonDeleted(friend, ""))
		result, err := f.h.RollbackPerson(ctx, friend, 1)
		f.restored(result, err)
		if row, err := f.read.GetAssociation(ctx, domain.MainBranchID, witnessed); err != nil || row == nil {
			t.Errorf("the family's association = %+v, %v, want it back", row, err)
		}

		f.write("Person", domain.NewPersonDeleted(friend, ""))
		f.write("Family", domain.NewFamilyDeleted(family, ""))
		result, err = f.h.RollbackPerson(ctx, friend, 1)
		f.restored(result, err, "association")
	})
	t.Run("a child who is now an ancestor", func(t *testing.T) {
		f := newRestoreFixture(t)
		person, parent, middle := f.person("Avery"), f.person("Parent"), f.person("Middle")
		f.family(&parent, nil, person)
		own := f.family(&person, nil, middle)
		f.write("Person", domain.NewPersonDeleted(person, ""))
		// Main keeps the family with its partner gone; the parent becomes a
		// descendant of it.
		f.write("Family", domain.NewFamilyUpdated(own, map[string]any{"partner1_id": person.String()}))
		f.family(&middle, nil, parent)
		result, err := f.h.RollbackPerson(ctx, person, 1)
		f.restored(result, err, "family")
	})
	t.Run("a cascaded record deleted by an event of its own", func(t *testing.T) {
		f := newRestoreFixture(t)
		person := f.person("Avery")
		fact := f.write("LifeEvent", domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &person, FactType: domain.FactPersonResidence})
		f.write("Person", domain.NewPersonDeleted(person, ""))
		f.write("LifeEvent", domain.NewLifeEventDeleted(fact, ""))
		result, err := f.h.RollbackPerson(ctx, person, 1)
		f.restored(result, err, "life_event")
	})
	t.Run("a citation of a restored source", func(t *testing.T) {
		f := newRestoreFixture(t)
		source, person := f.source("Register"), f.person("Avery")
		kept, lost := f.citation(source, person, nil), f.person("Lost")
		f.citation(source, lost, nil)
		f.write("Source", domain.NewSourceDeleted(source, ""))
		f.write("Person", domain.NewPersonDeleted(lost, ""))
		result, err := f.h.RollbackSource(ctx, source, 1)
		f.restored(result, err, "citation")
		if row, err := f.read.GetCitation(ctx, domain.MainBranchID, kept); err != nil || row == nil {
			t.Errorf("the citation whose owner is there = %+v, %v, want it back", row, err)
		}
	})
}

// TestRestore_StalePlanStoresNothing (#1613): when main moves between the
// replay and the append, the append is refused whole.
func TestRestore_StalePlanStoresNothing(t *testing.T) {
	ctx := context.Background()
	f := newRestoreFixture(t)
	person := f.person("Avery")
	f.write("LifeEvent", domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &person, FactType: domain.FactPersonResidence})
	f.write("Person", domain.NewPersonDeleted(person, ""))
	head := f.head()

	f.events.beforeAppend = func() { f.person("Elsewhere") }
	if _, err := f.h.RollbackPerson(ctx, person, 1); !errors.Is(err, repository.ErrMainMoved) {
		t.Fatalf("err = %v, want ErrMainMoved", err)
	}
	if got := f.head(); got != head+1 {
		t.Errorf("the log gained %d events, want only the other write", got-head)
	}
	if row, err := f.read.GetPerson(ctx, domain.MainBranchID, person); err != nil || row != nil {
		t.Errorf("person = %+v, %v, want still deleted", row, err)
	}

	f.events.appends = 0
	result, err := f.h.RollbackPerson(ctx, person, 1)
	f.restored(result, err)
	if f.events.appends != 1 {
		t.Errorf("the restore made %d appends, want one", f.events.appends)
	}
}

func TestRestore_RefusesWhatItCannotRestore(t *testing.T) {
	ctx := context.Background()
	f := newRestoreFixture(t)
	person := f.person("Avery")
	f.write("Person", domain.NewPersonDeleted(person, ""))

	for name, tt := range map[string]struct {
		restore func() (*command.RollbackResult, error)
		want    error
	}{
		"version zero":         {func() (*command.RollbackResult, error) { return f.h.RollbackPerson(ctx, person, 0) }, command.ErrRollbackInvalidVersion},
		"the delete itself":    {func() (*command.RollbackResult, error) { return f.h.RollbackPerson(ctx, person, 2) }, command.ErrRollbackInvalidVersion},
		"another type's id":    {func() (*command.RollbackResult, error) { return f.h.RollbackFamily(ctx, person, 1) }, query.ErrNoEvents},
		"an id main never had": {func() (*command.RollbackResult, error) { return f.h.RollbackPerson(ctx, uuid.New(), 1) }, query.ErrNoEvents},
		"a branch-scoped handler": {func() (*command.RollbackResult, error) {
			return f.h.WithBranch(&domain.Branch{ID: uuid.New()}).RollbackPerson(ctx, person, 1)
		}, command.ErrRollbackNotBranchScoped},
	} {
		if _, err := tt.restore(); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tt.want)
		}
	}

	// An earlier delete is no version to go back to once the person is back
	// and deleted again.
	result, err := f.h.RollbackPerson(ctx, person, 1)
	f.restored(result, err)
	f.write("Person", domain.NewPersonDeleted(person, ""))
	if _, err := f.h.RollbackPerson(ctx, person, 2); !errors.Is(err, command.ErrRollbackInvalidVersion) {
		t.Errorf("rollback to a delete: err = %v, want ErrRollbackInvalidVersion", err)
	}

	// A person merged into another is not deleted: the refusal names the
	// survivor.
	merged, survivor := f.person("Twin"), f.person("Survivor")
	f.merge(survivor, merged)
	_, err = f.h.RollbackPerson(ctx, merged, 1)
	var away *command.MergedAwayError
	if !errors.As(err, &away) || !errors.Is(err, command.ErrRollbackDeletedEntity) || !strings.Contains(err.Error(), "Survivor") {
		t.Errorf("merged away: err = %v, want a MergedAwayError naming the survivor", err)
	}
}

// TestRestorePerson_FileAttachedLater: a restored item carries the file of the
// event that brought it, whichever kind that is and wherever the file is, and
// can be restored again from that restore.
func TestRestorePerson_FileAttachedLater(t *testing.T) {
	for _, storage := range fileStorages() {
		t.Run(storage.name, func(t *testing.T) {
			ctx := context.Background()
			f := newRestoreFixture(t)
			f.h = storage.handler(f.h)
			person := f.person("Avery")
			item := func(title string, file domain.EventFile) uuid.UUID {
				return f.write("Media", storage.event(t, domain.WithEventFile(domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(),
					EntityType: "person", EntityID: person, Title: title, MimeType: "image/png"}, file)))
			}
			attached := item("Portrait", domain.EventFile{})
			f.write("Media", storage.event(t, domain.NewMediaContentAttached(attached, "image/png", "p.png", []byte("the file"), []byte("small"))))
			uploaded := item("Upload", domain.EventFile{Data: []byte("uploaded"), Thumbnail: []byte("tiny"), Size: 8})
			empty := item("Lost", domain.EventFile{})

			for range 2 {
				deleted := f.version(person) + 1
				f.write("Person", domain.NewPersonDeleted(person, ""))
				result, err := f.h.RollbackPerson(ctx, person, 1)
				if deleted == 2 {
					f.restored(result, err)
				} else if err != nil {
					t.Fatal(err)
				}
				storage.check(t, f.events, f.read, attached, "the file", "small")
				storage.check(t, f.events, f.read, uploaded, "uploaded", "tiny")
				storage.check(t, f.events, f.read, empty, "", "")
			}
		})
	}
}

// BenchmarkRestorePerson restores a person from logs of two sizes: the replay
// reads main once and looks nothing up by scanning, so ten times the log is
// about ten times the time.
func BenchmarkRestorePerson(b *testing.B) {
	for _, persons := range []int{1_000, 10_000} {
		b.Run(fmt.Sprintf("%d_persons", persons), func(b *testing.B) {
			ctx := context.Background()
			events, read := memory.NewEventStore(), memory.NewReadModelStore()
			projector := repository.NewProjector(read, nil)
			write := func(streamType string, event domain.Event) uuid.UUID {
				id := event.AggregateID()
				version, err := events.GetStreamVersion(ctx, id, domain.MainBranchID)
				if err != nil {
					b.Fatal(err)
				}
				if err := events.Append(ctx, id, streamType, []domain.Event{event}, -1, repository.MainScope); err != nil {
					b.Fatal(err)
				}
				if err := projector.Project(ctx, event, version+1, domain.MainBranchID); err != nil {
					b.Fatal(err)
				}
				return id
			}
			source := write("Source", domain.SourceCreated{BaseEvent: domain.NewBaseEvent(), SourceID: uuid.New(), SourceType: domain.SourceBook, Title: "Register"})
			var person, previous uuid.UUID
			for i := range persons {
				id := write("Person", domain.NewPersonCreated(domain.NewPerson("Avery", "Sample")))
				write("Person", domain.NameAdded{BaseEvent: domain.NewBaseEvent(), PersonID: id, NameID: uuid.New(), GivenName: "Avery", Surname: "Sample", IsPrimary: true})
				fact := write("LifeEvent", domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &id, FactType: domain.FactPersonResidence})
				write("Citation", domain.CitationCreated{BaseEvent: domain.NewBaseEvent(), CitationID: uuid.New(), SourceID: source, FactType: domain.FactPersonResidence, FactOwnerID: id, FactID: &fact})
				if i%2 == 1 {
					family := write("Family", domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: &previous})
					write("Family", domain.ChildLinkedToFamily{BaseEvent: domain.NewBaseEvent(), FamilyID: family, PersonID: id, RelationshipType: domain.ChildBiological})
				}
				previous = id
				if i == persons/2 {
					person = id
				}
			}
			h := command.NewHandler(events, read)

			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				write("Person", domain.NewPersonDeleted(person, ""))
				b.StartTimer()
				if _, err := h.RollbackPerson(ctx, person, 1); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestRestore_FileOnlyMainsRowStores: while a branch shows a deleted photo,
// main's row keeps its file, so once the photo is back that row stores the file
// although no event gave it back. Deleting the linked copy that did get it hands
// nothing on, and the log's last word is that no item has the file. The photo's
// next restore, or the revert of a merge that deleted it, still brings it.
func TestRestore_FileOnlyMainsRowStores(t *testing.T) {
	for name, again := range map[string]func(t *testing.T, f *revertFixture, owner, photo uuid.UUID) (back uuid.UUID){
		"its owner is deleted and restored": func(t *testing.T, f *revertFixture, owner, photo uuid.UUID) uuid.UUID {
			f.deleteAndRestore(t, owner)
			return photo
		},
		"the owner of a copy that never had it is deleted and restored": func(t *testing.T, f *revertFixture, _, photo uuid.UUID) uuid.UUID {
			cy := f.person("Cy")
			link, err := f.h.LinkMedia(context.Background(), command.LinkMediaInput{ID: photo, EntityType: "person", EntityID: cy})
			if err != nil {
				t.Fatal(err)
			}
			f.deleteAndRestore(t, cy)
			return link.ID
		},
		"a merge that deleted it is reverted": func(_ *testing.T, f *revertFixture, _, photo uuid.UUID) uuid.UUID {
			f.fork()
			f.change("Media", domain.NewMediaDeleted(photo, ""))
			f.mergeBranch()
			f.revert(nil)
			return photo
		},
	} {
		for _, storage := range fileStorages() {
			t.Run(name+", file "+storage.name, func(t *testing.T) {
				ctx := context.Background()
				f := newRevertFixture(t)
				f.h = storage.handler(f.h)
				ada, bob := f.person("Ada"), f.person("Bob")
				portrait := newMedia(ada, "portrait")
				photo := f.write("Media", storage.event(t, portrait))
				link, err := f.h.LinkMedia(ctx, command.LinkMediaInput{ID: photo, EntityType: "person", EntityID: bob})
				if err != nil {
					t.Fatal(err)
				}
				f.fork()
				f.change("Media", updateMedia(photo, map[string]any{"title": "On the branch"}))
				f.deleteAndRestore(t, ada)
				if err := f.h.DeleteMedia(ctx, link.ID, f.version(link.ID), ""); err != nil {
					t.Fatal(err)
				}
				if err := f.h.DeleteBranch(ctx, f.branch.ID); err != nil {
					t.Fatal(err)
				}

				back := again(t, f, ada, photo)
				storage.check(t, f.events, f.read, back, "portrait", "tportrait")
			})
		}
	}
}

func (f *restoreFixture) deleteAndRestore(t *testing.T, person uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	if err := f.h.DeletePerson(ctx, command.DeletePersonInput{ID: person, Version: f.version(person)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.RollbackPerson(ctx, person, 1); err != nil {
		t.Fatal(err)
	}
}
