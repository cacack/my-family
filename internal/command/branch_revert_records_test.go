package command_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

func newMedia(owner uuid.UUID, title string) domain.MediaCreated {
	return domain.MediaCreated{
		BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), EntityType: "person", EntityID: owner, Title: title,
		MimeType: "image/png", MediaType: domain.MediaPhoto, Filename: title + ".png", FileSize: int64(len(title)), FileData: []byte(title), ThumbnailData: []byte("t" + title),
	}
}

func updateMedia(id uuid.UUID, changes map[string]any) domain.Event {
	return domain.NewMediaUpdated(id, changes)
}

func (f *revertFixture) media(id uuid.UUID) *repository.MediaReadModel {
	f.t.Helper()
	return must(f.read.GetMediaWithData(context.Background(), domain.MainBranchID, id))
}

// TestRevertMerge_PersonMerged: a merge that combined two people cannot be
// undone, says whom, and writes nothing.
func TestRevertMerge_PersonMerged(t *testing.T) {
	f := newRevertFixture(t)
	ada, augusta := f.person("Ada"), f.person("Augusta")
	f.fork()
	if _, err := f.h.WithBranch(f.branch).MergePersons(context.Background(), command.MergePersonsInput{
		SurvivorID: ada, MergedID: augusta, SurvivorVersion: 1, MergedVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
	f.mergeBranch()
	plan := f.refusedWith(nil, command.ErrMergeRevertUnsupported)
	if len(plan.Refused) != 1 || plan.Refused[0].StreamID != ada || plan.Refused[0].EntityName != "Ada Sample" ||
		!strings.HasPrefix(plan.Refused[0].Reason, "This merge combined Augusta Sample into Ada Sample.") {
		t.Errorf("refused = %+v", plan.Refused)
	}
	if plan := f.precheck(nil); !errors.Is(plan.Refusal, command.ErrMergeRevertUnsupported) || len(plan.Refused) != 1 {
		t.Errorf("precheck = %+v", plan)
	}
}

// TestRevertMerge_FollowsPersonMerges: what the merge deleted comes back under
// the person its owner has been merged into since, and a reference the merge
// changed is put back to them.
func TestRevertMerge_FollowsPersonMerges(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	f := newRevertFixture(t)
	ada, augusta, child := f.person("Ada"), f.person("Augusta"), f.person("Child")
	residence := domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &ada, FactType: domain.FactPersonResidence}
	f.write("event", residence)
	family := f.family(&ada, nil, child)
	second := f.family(&child, nil, ada)
	f.fork()
	f.change("event", domain.NewLifeEventDeleted(residence.EventID, ""))
	f.change("Family", domain.NewFamilyUpdated(family, map[string]any{"partner1_id": nil}))
	f.change("Family", domain.NewChildUnlinkedFromFamily(second, ada))
	f.mergeBranch()
	f.merge(augusta, ada)

	f.write("Family", domain.NewChildUnlinkedFromFamily(family, child)) // or she is her own ancestor
	f.wantAdded(f.revert(nil), "LifeEventRestored", "FamilyUpdated", "ChildLinkedToFamily")
	if e := must(f.read.GetEvent(ctx, main, residence.EventID)); e == nil || e.OwnerID != augusta {
		t.Errorf("life event = %+v", e)
	}
	if fam := must(f.read.GetFamily(ctx, main, family)); fam.Partner1ID == nil || *fam.Partner1ID != augusta {
		t.Errorf("family = %+v", fam)
	}
	children := must(f.read.GetFamilyChildren(ctx, main, second))
	if len(children) != 1 || children[0].PersonID != augusta {
		t.Errorf("children = %+v", children)
	}
}

// TestRevertMerge_Names: a removed name comes back and an added one goes, the
// primary mark returns to the name that had it, and one main has made primary
// since steps down for it when the caller says so.
func TestRevertMerge_Names(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	f := newRevertFixture(t)
	ada := f.person("Ada")
	name := func(given string, primary bool) domain.NameAdded {
		return domain.NameAdded{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: uuid.New(), GivenName: given, Surname: "Sample", IsPrimary: primary}
	}
	birth, married := name("Ada", true), name("Augusta", false)
	birth.GedcomValue = "Ada  /Sample/"
	f.write("Person", birth, married)
	f.fork()
	nick := name("Addie", true)
	f.change("Person",
		domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: birth.NameID, GivenName: "Adah", Surname: "Sample"},
		nick, domain.NewNameRemoved(ada, married.NameID))
	f.mergeBranch()
	if got := f.row(ada).GivenName; got != "Addie" {
		t.Fatalf("after the merge she is %q", got)
	}

	other := name("Countess", true)
	f.write("Person", domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: nick.NameID, GivenName: "Addie", Surname: "Sample"}, other)
	plan := f.precheck(nil)
	if len(plan.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v", plan.Conflicts)
	}
	for _, field := range plan.Conflicts[0].Fields {
		if field.Label != "Name" {
			t.Errorf("a name conflict lists %+v", field)
		}
	}
	f.revert(decisions{ada: command.RevertRevert})
	names := map[uuid.UUID]repository.PersonNameReadModel{}
	for _, n := range must(f.read.GetPersonNames(ctx, main, ada)) {
		names[n.ID] = n
	}
	if len(names) != 3 || !names[birth.NameID].IsPrimary || names[birth.NameID].GedcomValue != "Ada  /Sample/" ||
		names[married.NameID].GivenName != "Augusta" || names[other.NameID].IsPrimary {
		t.Errorf("names = %+v", names)
	}
	if got := f.row(ada).GivenName; got != "Ada" {
		t.Errorf("she is %q", got)
	}
}

// TestRevertMerge_PrimaryNameSince: main has since made primary a name the
// merge added or edited. Undoing it gives the mark back to the name that had
// it, so she is not left with the merge's name.
func TestRevertMerge_PrimaryNameSince(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	for _, tt := range []struct {
		name string
		// existed says the merge edits the name rather than adding it, and
		// birthGone that main has removed the earlier primary name.
		existed, birthGone bool
		wantNames          int
		wantPrimary        string
		wantGiven          string
	}{
		{name: "an added name", wantNames: 1, wantPrimary: "Ada", wantGiven: "Ada"},
		{name: "an edited name", existed: true, wantNames: 2, wantPrimary: "Ada", wantGiven: "Ada"},
		{name: "an added name, the earlier one removed", birthGone: true, wantGiven: "Ada"},
		{name: "an edited name, the earlier one removed", existed: true, birthGone: true, wantNames: 1, wantPrimary: "Addie", wantGiven: "Addie"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRevertFixture(t)
			ada := f.person("Ada")
			birth := domain.NameAdded{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: uuid.New(), GivenName: "Ada", Surname: "Sample", IsPrimary: true}
			nick := domain.NameAdded{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: uuid.New(), GivenName: "Addie", Surname: "Sample"}
			f.write("Person", birth)
			if tt.existed {
				f.write("Person", nick)
			}
			f.fork()
			if tt.existed {
				f.change("Person", domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: nick.NameID, GivenName: "Adelaide", Surname: "Sample"})
			} else {
				f.change("Person", nick)
			}
			f.mergeBranch()
			yes := true
			if _, err := f.h.UpdateName(ctx, command.UpdateNameInput{PersonID: ada, NameID: nick.NameID, IsPrimary: &yes}); err != nil {
				t.Fatal(err)
			}
			if tt.birthGone {
				f.write("Person", domain.NewNameRemoved(ada, birth.NameID))
			}

			f.revert(decisions{ada: command.RevertRevert})
			names := must(f.read.GetPersonNames(ctx, main, ada))
			var primary []string
			for _, n := range names {
				if n.IsPrimary {
					primary = append(primary, n.GivenName)
				}
			}
			if len(names) != tt.wantNames || strings.Join(primary, ",") != tt.wantPrimary {
				t.Errorf("names = %+v, want %d with %q primary", names, tt.wantNames, tt.wantPrimary)
			}
			if got := f.row(ada); got.GivenName != tt.wantGiven || got.FullName != tt.wantGiven+" Sample" {
				t.Errorf("she is %q (%q), want %q", got.GivenName, got.FullName, tt.wantGiven)
			}
		})
	}
}

// TestRevertMerge_PairDismissedAnew: a pair the branch restored and dismissed
// again gets its earlier reason back.
func TestRevertMerge_PairDismissedAnew(t *testing.T) {
	f := newRevertFixture(t)
	pair := must(domain.NewDuplicatePair(f.person("Ada"), f.person("Bob")))
	f.write("DuplicatePair", domain.NewDuplicateDismissed(pair, "Different parents"))
	f.fork()
	f.change("DuplicatePair", domain.NewDuplicateRestored(pair), domain.NewDuplicateDismissed(pair, "Different parish"))
	f.mergeBranch()
	f.wantAdded(f.revert(nil), "DuplicateDismissed")
	if d := must(f.read.GetDuplicateDismissal(context.Background(), domain.MainBranchID, pair.ID())); d == nil || d.Reason != "Different parents" {
		t.Errorf("dismissal = %+v", d)
	}
}

// TestRevertMerge_CascadeKeepsLaterValues: what only a cascade of the merge
// changed is put back while nothing replaced it, and left alone otherwise.
func TestRevertMerge_CascadeKeepsLaterValues(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	setup := func(t *testing.T) (f *revertFixture, ada, bob, parents, first, second uuid.UUID) {
		f = newRevertFixture(t)
		ada, bob = f.person("Ada"), f.person("Bob")
		mother := f.person("Mother")
		parents = f.family(&mother, nil, ada)
		photo := newMedia(bob, "picnic")
		f.write("Media", photo)
		tag := func() uuid.UUID {
			return f.write("MediaTag", domain.MediaTagCreated{BaseEvent: domain.NewBaseEvent(), TagID: uuid.New(), MediaID: photo.MediaID, PersonID: &ada})
		}
		first, second = tag(), tag()
		f.fork()
		f.change("Person", domain.NewPersonDeleted(ada, ""))
		f.mergeBranch()
		f.write("MediaTag", domain.NewMediaTagUpdated(second, map[string]any{"person_id": bob.String()}))
		return f, ada, bob, parents, first, second
	}
	t.Run("reverted", func(t *testing.T) {
		f, ada, bob, parents, first, second := setup(t)
		f.wantAdded(f.revert(nil), "PersonRestored", "ChildLinkedToFamily", "MediaTagUpdated")
		if tag := must(f.read.GetMediaTag(ctx, main, first)); tag.PersonID == nil || *tag.PersonID != ada {
			t.Errorf("first tag = %+v", tag)
		}
		if tag := must(f.read.GetMediaTag(ctx, main, second)); tag.PersonID == nil || *tag.PersonID != bob {
			t.Errorf("second tag = %+v", tag)
		}
		if children := must(f.read.GetFamilyChildren(ctx, main, parents)); len(children) != 1 {
			t.Errorf("children = %+v", children)
		}
	})
	t.Run("the person kept gone", func(t *testing.T) {
		f, ada, _, parents, first, _ := setup(t)
		plan := f.precheck(decisions{ada: command.RevertKeep})
		if plan.RecordCount != 0 || len(plan.Blockers) != 0 || outcomeOf(t, plan, first) != command.RevertKept || outcomeOf(t, plan, parents) != command.RevertKept {
			t.Errorf("plan = %+v", plan)
		}
	})
}

// TestRevertMerge_MediaFiles: a photo the merge deleted comes back with its
// file, wherever that is, and as its owner's profile photo; the file of one the
// merge added goes to the copy main has linked since.
func TestRevertMerge_MediaFiles(t *testing.T) {
	for _, storage := range fileStorages() {
		t.Run(storage.name, func(t *testing.T) {
			ctx := context.Background()
			f := newRevertFixture(t)
			f.h = storage.handler(f.h)
			ada, bob := f.person("Ada"), f.person("Bob")
			portrait := newMedia(ada, "portrait")
			f.write("Media", storage.event(t, portrait), updateMedia(portrait.MediaID, map[string]any{"profile_photo": true}))
			f.fork()
			f.change("Media", domain.NewMediaDeleted(portrait.MediaID, ""))
			added := newMedia(ada, "added")
			f.change("Media", storage.event(t, added))
			f.mergeBranch()
			link, err := f.h.LinkMedia(ctx, command.LinkMediaInput{ID: added.MediaID, EntityType: "person", EntityID: bob})
			if err != nil {
				t.Fatal(err)
			}

			f.wantAdded(f.revert(nil), "MediaContentAttached", "MediaDeleted", "MediaRestored")
			if got := f.media(portrait.MediaID); got == nil || !got.ProfilePhoto {
				t.Errorf("portrait = %+v", got)
			}
			storage.check(t, f.events, f.read, portrait.MediaID, "portrait", "tportrait")
			if got := f.media(added.MediaID); got != nil {
				t.Errorf("added = %+v", got)
			}
			storage.check(t, f.events, f.read, link.ID, "added", "tadded")
		})
	}
}

// TestRevertMerge_ProfilePhoto: another profile photo chosen since is not
// replaced without a decision, and one kept by a decision stays the only one.
func TestRevertMerge_ProfilePhoto(t *testing.T) {
	setup := func(t *testing.T) (f *revertFixture, first, second, third uuid.UUID) {
		f = newRevertFixture(t)
		ada := f.person("Ada")
		for i, id := range []*uuid.UUID{&first, &second, &third} {
			*id = f.write("Media", newMedia(ada, []string{"first", "second", "third"}[i]))
		}
		mark := func(on bool) map[string]any { return map[string]any{"profile_photo": on} }
		f.write("Media", updateMedia(first, mark(true)))
		f.fork()
		f.change("Media", updateMedia(first, mark(false)))
		f.change("Media", updateMedia(second, mark(true)))
		f.mergeBranch()
		return f, first, second, third
	}
	marked := func(f *revertFixture, ids ...uuid.UUID) []uuid.UUID {
		var out []uuid.UUID
		for _, id := range ids {
			if f.media(id).ProfilePhoto {
				out = append(out, id)
			}
		}
		return out
	}
	t.Run("the merge's choice", func(t *testing.T) {
		f, first, second, third := setup(t)
		f.wantAdded(f.revert(nil), "MediaUpdated", "MediaUpdated")
		if got := marked(f, first, second, third); !slices.Equal(got, []uuid.UUID{first}) {
			t.Errorf("marked = %v", got)
		}
	})
	t.Run("another since", func(t *testing.T) {
		f, first, second, third := setup(t)
		f.write("Media", updateMedia(second, map[string]any{"profile_photo": nil}))
		f.write("Media", updateMedia(third, map[string]any{"profile_photo": true}))
		plan := f.refusedWith(nil, command.ErrMergeRevertConflicts)
		if c := plan.Conflicts[0]; c.StreamID != first || c.Reason != command.RevertConflictChanged || c.Detail == "" {
			t.Errorf("conflict = %+v", c)
		}
		f.revert(decisions{first: command.RevertRevert})
		if got := marked(f, first, second, third); !slices.Equal(got, []uuid.UUID{first}) {
			t.Errorf("marked = %v", got)
		}
	})
	t.Run("yet another since it was decided", func(t *testing.T) {
		f, first, second, third := setup(t)
		f.write("Media", updateMedia(second, map[string]any{"profile_photo": nil}))
		f.write("Media", updateMedia(third, map[string]any{"profile_photo": true}))
		input := command.RevertMergeInput{
			BranchID: f.branch.ID, Resolutions: decisions{first: command.RevertRevert},
			States: map[uuid.UUID]string{first: f.precheck(nil).Conflicts[0].State},
		}
		f.write("Media", updateMedia(third, map[string]any{"profile_photo": nil}))
		fourth := f.write("Media", newMedia(f.media(first).EntityID, "fourth"))
		f.write("Media", updateMedia(fourth, map[string]any{"profile_photo": true}))
		if _, err := f.h.RevertMerge(context.Background(), input); !errors.Is(err, command.ErrMergeRevertConflicts) {
			t.Errorf("revert: err = %v, want ErrMergeRevertConflicts", err)
		}
		if got := marked(f, first, second, third, fourth); !slices.Equal(got, []uuid.UUID{fourth}) {
			t.Errorf("marked = %v", got)
		}
	})
	t.Run("another beside a changed title", func(t *testing.T) {
		f, first, second, third := setup(t)
		f.write("Media", updateMedia(second, map[string]any{"profile_photo": nil}))
		f.write("Media", updateMedia(first, map[string]any{"profile_photo": true}))
		f.fork()
		f.change("Media", updateMedia(first, map[string]any{"title": "Merged", "profile_photo": nil}))
		f.change("Media", updateMedia(second, map[string]any{"profile_photo": true}))
		f.mergeBranch()
		f.write("Media", updateMedia(first, map[string]any{"title": "Mine"}))
		shown := f.precheck(nil).Conflicts
		if len(shown) != 1 || shown[0].StreamID != first || len(shown[0].Fields) != 1 {
			t.Fatalf("conflicts = %+v, want the title of the first", shown)
		}
		input := command.RevertMergeInput{
			BranchID: f.branch.ID, Resolutions: decisions{first: command.RevertRevert},
			States: map[uuid.UUID]string{first: shown[0].State},
		}
		f.write("Media", updateMedia(second, map[string]any{"profile_photo": nil}))
		f.write("Media", updateMedia(third, map[string]any{"profile_photo": true}))
		res, err := f.h.RevertMerge(context.Background(), input)
		if !errors.Is(err, command.ErrMergeRevertConflicts) {
			t.Fatalf("revert: err = %v, want ErrMergeRevertConflicts", err)
		}
		if c := res.Plan.Conflicts[0]; c.Detail == "" || len(c.Fields) != 2 {
			t.Errorf("conflict = %+v, want the title and the photo", c)
		}
		if got := marked(f, first, second, third); !slices.Equal(got, []uuid.UUID{third}) {
			t.Errorf("marked = %v", got)
		}
	})
	t.Run("the merge's choice kept", func(t *testing.T) {
		f, first, second, third := setup(t)
		if _, err := f.h.PrecheckRevert(context.Background(), command.PrecheckRevertInput{BranchID: f.branch.ID, Resolutions: decisions{second: command.RevertKeep}}); err != nil {
			t.Fatal(err)
		}
		f.refusedWith(decisions{second: command.RevertKeep}, command.ErrMergeNothingToRevert)
		if got := marked(f, first, second, third); !slices.Equal(got, []uuid.UUID{second}) {
			t.Errorf("marked = %v", got)
		}
	})
}

// TestRevertMerge_MediaGroup: a photo that comes back takes its group's title
// and private mark as they are now, and a revert that would make only some of
// a group private is refused (#1676).
func TestRevertMerge_MediaGroup(t *testing.T) {
	setup := func(t *testing.T) (f *revertFixture, original, linked uuid.UUID) {
		f = newRevertFixture(t)
		ada, bob := f.person("Ada"), f.person("Bob")
		original = f.write("Media", newMedia(ada, "wedding"))
		res, err := f.h.LinkMedia(context.Background(), command.LinkMediaInput{ID: original, EntityType: "person", EntityID: bob})
		if err != nil {
			t.Fatal(err)
		}
		return f, original, res.ID
	}
	private := map[string]any{"restriction": "confidential", "title": "Private"}
	t.Run("restored", func(t *testing.T) {
		f, original, linked := setup(t)
		f.fork()
		f.change("Media", domain.NewMediaDeleted(linked, ""))
		f.mergeBranch()
		f.write("Media", updateMedia(original, private))
		f.wantAdded(f.revert(nil), "MediaRestored")
		if got := f.media(linked); got == nil || got.Title != "Private" || !got.Restriction.IsPrivate() || got.HasContent {
			t.Errorf("the copy = %+v, want the group's title and mark and no file of its own", got)
		}
	})
	t.Run("split", func(t *testing.T) {
		f, original, linked := setup(t)
		f.write("Media", updateMedia(original, private))
		f.write("Media", updateMedia(linked, private))
		f.fork()
		public := map[string]any{"restriction": nil}
		f.change("Media", updateMedia(original, public))
		f.change("Media", updateMedia(linked, public))
		f.mergeBranch()
		plan := f.refusedWith(decisions{linked: command.RevertKeep}, command.ErrMergeRevertBlocked)
		if b := plan.Blockers[0]; b.Kind != command.RevertBlockerSplitsPrivate || b.StreamID != original || b.ReferencedID != linked || b.Message == "" {
			t.Errorf("blocker = %+v", b)
		}
		f.revert(nil)
		if !f.media(original).Restriction.IsPrivate() || !f.media(linked).Restriction.IsPrivate() {
			t.Error("the group is not private again")
		}
	})
}

// TestRevertMerge_TwoMerges: two merges revert newest first with no decision,
// each to what the tree was before it.
func TestRevertMerge_TwoMerges(t *testing.T) {
	f := newRevertFixture(t)
	ada := f.person("Ada")
	f.write("Person", updatePerson(ada, map[string]any{"notes": "None"}))
	var branches []*domain.Branch
	for _, notes := range []string{"First", "Second"} {
		f.fork()
		f.change("Person", updatePerson(ada, map[string]any{"notes": notes}))
		f.mergeBranch()
		branches = append(branches, f.branch)
	}
	f.branch = branches[0]
	f.refusedWith(nil, command.ErrMergeRevertConflicts)
	for i, want := range []string{"First", "None"} {
		f.branch = branches[1-i]
		f.revert(nil)
		if got := f.row(ada).Notes; got != want {
			t.Errorf("notes = %q, want %q", got, want)
		}
	}
}

// TestMergeCompleteness_TagsAndDuplicatePairs: a merge that replayed photo
// tags or duplicate pairs reads as complete, also once main has removed the
// photo or marked the pair again, and can be reverted.
func TestMergeCompleteness_TagsAndDuplicatePairs(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	ada, bob := f.person("Ada"), f.person("Bob")
	photo := f.write("Media", newMedia(ada, "photo"))
	other := f.write("Media", newMedia(ada, "other"))
	pair := must(domain.NewDuplicatePair(ada, bob))
	dismissed := domain.NewDuplicateDismissed(pair, "")
	f.write("DuplicatePair", dismissed)
	f.fork()
	tag := func(media uuid.UUID) uuid.UUID {
		return f.change("MediaTag", domain.MediaTagCreated{BaseEvent: domain.NewBaseEvent(), TagID: uuid.New(), MediaID: media, PersonID: &bob})
	}
	first, second := tag(photo), tag(other)
	f.change("DuplicatePair", domain.DuplicateRestored{BaseEvent: domain.NewBaseEvent(), PairID: dismissed.PairID, Person1ID: ada, Person2ID: bob})
	f.mergeBranch()

	complete := func() {
		t.Helper()
		state, err := f.h.MergeCompleteness(ctx, must(f.branches.Get(ctx, f.branch.ID)))
		if err != nil || state.State != command.MergeStateComplete {
			t.Fatalf("completeness = %+v, %v, want complete", state, err)
		}
	}
	complete()
	f.write("Media", domain.NewMediaDeleted(photo, ""))
	complete()

	plan := f.precheck(nil)
	if outcomeOf(t, plan, first) != command.RevertAlreadyUndone || outcomeOf(t, plan, second) != command.RevertDeleted {
		t.Errorf("records = %+v", plan.Records)
	}
	f.wantAdded(f.revert(nil), "MediaTagDeleted", "DuplicateDismissed")
	if must(f.read.GetDuplicateDismissal(ctx, domain.MainBranchID, dismissed.PairID)) == nil {
		t.Error("the dismissal did not come back")
	}

	// A row the read model lost is repaired, not taken for removed.
	f = newRevertFixture(t)
	ada = f.person("Ada")
	photo = f.write("Media", newMedia(ada, "photo"))
	f.fork()
	first = f.change("MediaTag", domain.MediaTagCreated{BaseEvent: domain.NewBaseEvent(), TagID: uuid.New(), MediaID: photo})
	f.mergeBranch()
	mustDo(f.read.DeleteMediaTag(ctx, domain.MainBranchID, first))
	f.refusedWith(nil, command.ErrMergeIncomplete)
	if _, err := f.h.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: f.branch.ID}); err != nil {
		t.Fatal(err)
	}
	f.revert(nil)
}
