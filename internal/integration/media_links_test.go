package integration_test

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// linkedUpload uploads a PNG to one person and links it to two more and a
// family (#1868), returning the uploaded item.
func linkedUpload(t *testing.T, ctx context.Context, h *command.Handler) uuid.UUID {
	t.Helper()
	var people []uuid.UUID
	for _, name := range []string{"John", "Jane", "Jim"} {
		p, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: name, Surname: "Doe"})
		if err != nil {
			t.Fatalf("create person: %v", err)
		}
		people = append(people, p.ID)
	}
	// John alone partners the family, so that Jane, Jim and the family can be
	// deleted.
	family, err := h.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &people[0]})
	if err != nil {
		t.Fatalf("create family: %v", err)
	}
	up, err := h.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: people[0], Title: "City directory", Description: "1923 page",
		MediaType: "document", Filename: "doe_city-directory_1923.png", FileData: parityPNG(t),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	for _, owner := range []struct {
		entityType string
		id         uuid.UUID
	}{{"person", people[1]}, {"person", people[2]}, {"family", family.ID}} {
		if _, err := h.LinkMedia(ctx, command.LinkMediaInput{ID: up.ID, EntityType: owner.entityType, EntityID: owner.id}); err != nil {
			t.Fatalf("link to %s: %v", owner.entityType, err)
		}
	}
	return up.ID
}

// TestLinkMedia_StoresTheFileOnce links one upload to several owners on every
// backend (#1868): one item stores the bytes and the others show them, a
// replay of the log rebuilds the group, removing the item that stores the
// file (by unlinking it or deleting its owner) hands the file on, and a GEDCOM
// export writes one OBJE record that re-imports as one group.
func TestLinkMedia_StoresTheFileOnce(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			uploaded := linkedUpload(t, ctx, h)
			png := parityPNG(t)

			// One of the four items stores the file; all show it.
			checkGroup := func(t *testing.T, rs repository.ReadModelStore, wantItems int) []repository.MediaReadModel {
				t.Helper()
				all, err := rs.ListAllMedia(ctx, domain.MainBranchID)
				if err != nil {
					t.Fatalf("list media: %v", err)
				}
				if len(all) != wantItems || all[0].GroupID == nil {
					t.Fatalf("media = %+v, want %d grouped items", all, wantItems)
				}
				stored := 0
				for _, m := range all {
					if m.GroupID == nil || *m.GroupID != *all[0].GroupID || m.Title != "City directory" {
						t.Errorf("item %+v is not in the group with its title", m)
					}
					if m.HasContent {
						stored++
					}
					holder, err := repository.MediaContentHolder(ctx, rs, domain.MainBranchID, &m)
					if err != nil || holder == nil {
						t.Fatalf("content holder of %s = %v, %v; want one", m.EntityType, holder, err)
					}
					data, err := rs.GetMediaWithData(ctx, domain.MainBranchID, holder.ID)
					if err != nil || data == nil || !bytes.Equal(data.FileData, png) {
						t.Errorf("file shown by %s's item is not the upload", m.EntityType)
					}
				}
				if stored != 1 {
					t.Errorf("%d items store the file, want 1", stored)
				}
				return all
			}
			checkGroup(t, st.read, 4)

			fresh := backend.setup(t)
			replayLog(t, ctx, st.events, fresh.read)
			checkGroup(t, fresh.read, 4)

			// Unlinking the uploaded item hands its file on.
			m, err := st.read.GetMedia(ctx, domain.MainBranchID, uploaded)
			if err != nil || m == nil {
				t.Fatalf("get uploaded: %v, %v", m, err)
			}
			if err := h.DeleteMedia(ctx, uploaded, m.Version, "unlink"); err != nil {
				t.Fatalf("unlink: %v", err)
			}
			all := checkGroup(t, st.read, 3)

			// Deleting the owner of the item now holding it hands it on again.
			holder := all[slices.IndexFunc(all, func(m repository.MediaReadModel) bool { return m.HasContent })]
			switch holder.EntityType {
			case "person":
				owner, err := st.read.GetPerson(ctx, domain.MainBranchID, holder.EntityID)
				if err != nil || owner == nil {
					t.Fatalf("get owner: %v, %v", owner, err)
				}
				err = h.DeletePerson(ctx, command.DeletePersonInput{ID: owner.ID, Version: owner.Version})
				if err != nil {
					t.Fatalf("delete person: %v", err)
				}
			default:
				owner, err := st.read.GetFamily(ctx, domain.MainBranchID, holder.EntityID)
				if err != nil || owner == nil {
					t.Fatalf("get owner: %v, %v", owner, err)
				}
				if err := h.DeleteFamily(ctx, command.DeleteFamilyInput{ID: owner.ID, Version: owner.Version}); err != nil {
					t.Fatalf("delete family: %v", err)
				}
			}
			checkGroup(t, st.read, 2)

			// The export writes one OBJE record, which re-imports as one group.
			for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(st.read).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
					t.Fatalf("export %s: %v", version, err)
				}
				if n := strings.Count(buf.String(), " OBJE\n"); n != 1 {
					t.Fatalf("%s export has %d OBJE records, want 1:\n%s", version, n, buf.String())
				}
				again := backend.setup(t)
				h := command.NewHandlerWithBranches(again.events, again.read, again.branches, again.snapshots)
				if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "again.ged", Reader: &buf}); err != nil {
					t.Fatalf("re-import %s: %v", version, err)
				}
				items, err := again.read.ListAllMedia(ctx, domain.MainBranchID)
				if err != nil {
					t.Fatalf("list re-imported: %v", err)
				}
				exported, _ := st.read.ListAllMedia(ctx, domain.MainBranchID)
				if len(items) != len(exported) {
					t.Fatalf("%s re-import has %d items, want %d", version, len(items), len(exported))
				}
				for _, m := range items {
					if m.GroupID == nil || *m.GroupID != *items[0].GroupID || m.Title != "City directory" {
						t.Errorf("%s re-imported item %+v is not in one group", version, m)
					}
				}
			}
		})
	}
}

// TestMergePersons_KeepsOneLinkedItem merges two people who each show one
// linked upload on every backend (#2044): the survivor keeps one item of the
// group, which still shows the file the merged person's item stored and
// holds the tag drawn on it (#2048), the gallery lists it once, a replay of
// the log agrees, and a GEDCOM export
// links the OBJE record from the survivor once.
func TestMergePersons_KeepsOneLinkedItem(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			uploaded := linkedUpload(t, ctx, h)
			up, err := st.read.GetMedia(ctx, domain.MainBranchID, uploaded)
			if err != nil || up == nil {
				t.Fatalf("get upload: %v, %v", up, err)
			}
			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			var jane, jim repository.PersonReadModel
			for _, p := range persons {
				switch p.GivenName {
				case "Jane":
					jane = p
				case "Jim":
					jim = p
				}
			}
			john, err := st.read.GetPerson(ctx, domain.MainBranchID, up.EntityID)
			if err != nil || john == nil {
				t.Fatalf("get John: %v, %v", john, err)
			}
			// A tag on John's upload goes to Jane's item (#2048).
			if _, err := h.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: uploaded, PersonID: &jim.ID, Left: 1, Top: 1}); err != nil {
				t.Fatalf("tag: %v", err)
			}
			// John's upload stores the file; merging him into Jane drops it.
			if _, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: jane.ID, MergedID: john.ID, SurvivorVersion: jane.Version, MergedVersion: john.Version,
			}); err != nil {
				t.Fatalf("merge: %v", err)
			}

			png := parityPNG(t)
			checkGallery := func(t *testing.T, rs repository.ReadModelStore) {
				t.Helper()
				items, _, err := rs.ListMediaForEntity(ctx, "person", jane.ID, repository.ListOptions{Limit: 100, BranchID: domain.MainBranchID})
				if err != nil {
					t.Fatalf("list Jane's media: %v", err)
				}
				if err := repository.ShowGroupContent(ctx, rs, domain.MainBranchID, items); err != nil {
					t.Fatalf("show group content: %v", err)
				}
				if len(items) != 1 || !items[0].HasContent || !items[0].HasThumbnail {
					t.Fatalf("Jane's gallery = %+v, want one item showing the file and thumbnail", items)
				}
				holder, err := repository.MediaContentHolder(ctx, rs, domain.MainBranchID, &items[0])
				if err != nil || holder == nil {
					t.Fatalf("content holder = %v, %v", holder, err)
				}
				data, err := rs.GetMediaWithData(ctx, domain.MainBranchID, holder.ID)
				if err != nil || data == nil || !bytes.Equal(data.FileData, png) {
					t.Errorf("file shown by Jane's item is not the upload")
				}
				tags, err := rs.ListMediaTagsForMedia(ctx, domain.MainBranchID, items[0].ID)
				if err != nil || len(tags) != 1 || tags[0].PersonID == nil || *tags[0].PersonID != jim.ID {
					t.Errorf("Jane's item tags = %+v, %v; want John's upload's, naming Jim", tags, err)
				}
			}
			checkGallery(t, st.read)
			fresh := backend.setup(t)
			replayLog(t, ctx, st.events, fresh.read)
			checkGallery(t, fresh.read)

			for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(st.read).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
					t.Fatalf("export %s: %v", version, err)
				}
				var janeRecord string
				for _, record := range strings.Split(buf.String(), "\n0 ") {
					if strings.Contains(record, " INDI\n") && strings.Contains(record, "1 NAME Jane /Doe/") {
						janeRecord = record
					}
				}
				if n := strings.Count(janeRecord, "\n1 OBJE "); n != 1 {
					t.Errorf("%s export links Jane to %d OBJE, want 1:\n%s", version, n, janeRecord)
				}
			}
		})
	}
}

// mergePlacesGedcom links one OBJE record from two people, each under
// facts of their own.
const mergePlacesGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @O1@ OBJE
1 FILE census.jpg
2 FORM jpg
2 TITL Census page
0 @I1@ INDI
1 NAME John /Doe/
1 SEX M
1 BIRT
2 DATE 1900
2 OBJE @O1@
1 CENS
2 DATE 1910
2 OBJE @O1@
0 @I2@ INDI
1 NAME Jane /Doe/
1 SEX F
1 RESI
2 PLAC Springfield
2 OBJE @O1@
0 TRLR
`

// TestMergePersons_CarriesPlaces merges two people whose items of one media
// group sit under facts of their own on every backend (#2048): the survivor
// keeps one item, holding the places of both, a replay of the log agrees, a
// rollback of the kept item keeps them, and a GEDCOM export links the OBJE
// record once under each of the survivor's facts and nowhere else.
func TestMergePersons_CarriesPlaces(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergePlacesGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			var john, jane repository.PersonReadModel
			for _, p := range persons {
				switch p.GivenName {
				case "John":
					john = p
				case "Jane":
					jane = p
				}
			}
			if _, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: john.ID, MergedID: jane.ID, SurvivorVersion: john.Version, MergedVersion: jane.Version,
			}); err != nil {
				t.Fatalf("merge: %v", err)
			}
			events, err := st.read.ListEventsForPerson(ctx, domain.MainBranchID, john.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := []domain.MediaPlace{{FactType: domain.FactPersonBirth, FactID: &john.ID}}
			for _, e := range events {
				if e.FactType == domain.FactPersonCensus || e.FactType == domain.FactPersonResidence {
					want = append(want, domain.MediaPlace{FactType: e.FactType, FactID: &e.ID})
				}
			}
			if len(want) != 3 {
				t.Fatalf("John's places to expect = %+v, want birth, census and residence", want)
			}

			checkPlaces := func(t *testing.T, rs repository.ReadModelStore) {
				t.Helper()
				items, _, err := rs.ListMediaForEntity(ctx, "person", john.ID, repository.ListOptions{Limit: 100, BranchID: domain.MainBranchID})
				if err != nil {
					t.Fatalf("list John's media: %v", err)
				}
				if len(items) != 1 {
					t.Fatalf("John's media = %+v, want one item", items)
				}
				got := items[0].Places()
				if len(got) != len(want) {
					t.Fatalf("places = %+v, want %+v", got, want)
				}
				for _, p := range want {
					if !slices.ContainsFunc(got, p.Equal) {
						t.Errorf("places = %+v, missing %+v", got, p)
					}
				}
			}
			checkPlaces(t, st.read)
			fresh := backend.setup(t)
			replayLog(t, ctx, st.events, fresh.read)
			checkPlaces(t, fresh.read)

			items, _, err := st.read.ListMediaForEntity(ctx, "person", john.ID, repository.ListOptions{Limit: 100, BranchID: domain.MainBranchID})
			if err != nil || len(items) != 1 {
				t.Fatalf("list John's media: %v, %v", items, err)
			}
			if _, err := h.RollbackMedia(ctx, items[0].ID, 1); err != nil {
				t.Fatalf("rollback: %v", err)
			}
			checkPlaces(t, st.read)

			for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(st.read).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
					t.Fatalf("export %s: %v", version, err)
				}
				var johnRecord string
				for _, record := range strings.Split(buf.String(), "\n0 ") {
					if strings.Contains(record, " INDI\n") && strings.Contains(record, "1 NAME John /Doe/") {
						johnRecord = record
					}
				}
				if n := strings.Count(johnRecord, "\n2 OBJE "); n != 3 {
					t.Errorf("%s export links John's facts to %d OBJE, want 3:\n%s", version, n, johnRecord)
				}
				if n := strings.Count(johnRecord, "\n1 OBJE "); n != 0 {
					t.Errorf("%s export links John's record to %d OBJE, want 0:\n%s", version, n, johnRecord)
				}
				if n := strings.Count(buf.String(), " OBJE\n"); n != 1 {
					t.Errorf("%s export has %d OBJE records, want 1", version, n)
				}
			}
		})
	}
}

// marriageMediaGedcom is two records of one husband, each married in a family
// of his own to the same wife, with a photo under each marriage.
const marriageMediaGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @O1@ OBJE
1 FILE church.jpg
2 FORM image/jpeg
2 TITL Church
0 @O2@ OBJE
1 FILE party.jpg
2 FORM image/jpeg
2 TITL Party
0 @I1@ INDI
1 NAME John /Doe/
1 FAMS @F1@
0 @I2@ INDI
1 NAME Johnny /Doe/
1 FAMS @F2@
0 @I3@ INDI
1 NAME Jane /Roe/
1 FAMS @F1@
1 FAMS @F2@
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I3@
1 MARR
2 DATE 1925
2 OBJE @O1@
0 @F2@ FAM
1 HUSB @I2@
1 WIFE @I3@
1 MARR
2 DATE 1925
2 OBJE @O2@
0 TRLR
`

// TestMergePersons_KeepsMarriageMedia merges two people who are each a
// partner in a family of their own with the same spouse, on every backend.
// There is no family merge, only this: both families stay, each with its own
// ID, so media under their marriages need no new fact ID, as a merged
// person's do. The export links each under its own MARR, also from a replay
// (#1899).
func TestMergePersons_KeepsMarriageMedia(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(marriageMediaGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			byName := make(map[string]repository.PersonReadModel)
			for _, p := range persons {
				byName[p.GivenName] = p
			}
			john, johnny := byName["John"], byName["Johnny"]
			if _, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: john.ID, MergedID: johnny.ID, SurvivorVersion: john.Version, MergedVersion: johnny.Version,
			}); err != nil {
				t.Fatalf("merge: %v", err)
			}
			fresh := backend.setup(t)
			replayLog(t, ctx, st.events, fresh.read)

			for _, rs := range []repository.ReadModelStore{st.read, fresh.read} {
				families, err := rs.GetFamiliesForPerson(ctx, domain.MainBranchID, john.ID)
				if err != nil || len(families) != 2 {
					t.Fatalf("John's families = %+v, %v; want both", families, err)
				}
				want := map[string]string{"Church": "family > record family_marriage", "Party": "family > record family_marriage"}
				if got := mediaPositions(t, ctx, rs); !maps.Equal(got, want) {
					t.Errorf("positions = %v, want %v", got, want)
				}
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gedcomgo.Version70}); err != nil {
					t.Fatalf("export: %v", err)
				}
				records := make(map[string]string) // each record's lines by its xref
				for _, record := range strings.Split(buf.String(), "\n0 ") {
					xref, lines, _ := strings.Cut(record, " ")
					records[xref] = lines + "\n"
				}
				for family, title := range map[string]string{"@F1@": "Church", "@F2@": "Party"} {
					_, after, linked := strings.Cut(records[family], "\n1 MARR\n2 DATE 1925\n2 OBJE ")
					photo, _, _ := strings.Cut(after, "\n")
					if !linked || strings.Count(records[family], " OBJE @") != 1 || !strings.Contains(records[photo], "\n2 TITL "+title+"\n") {
						t.Errorf("%s wants one link, to %s under its MARR:\n%s", family, title, buf.String())
					}
				}
			}
		})
	}
}

// TestMergeBranch_DroppedItemKeepsItsPlaces merges two people on a branch, so
// the merge drops Jane's item of the census group and carries its residence
// place to John's item, then deletes John's item on main and merges the
// branch with main's side for it, on every backend (#2079). Main's delete
// wins over the carry, so the merge refuses to replay the drop of Jane's
// item, naming it; leaving that drop out too keeps her item on main, on
// John now, with its place.
func TestMergeBranch_DroppedItemKeepsItsPlaces(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergePlacesGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			var john, jane repository.PersonReadModel
			for _, p := range persons {
				switch p.GivenName {
				case "John":
					john = p
				case "Jane":
					jane = p
				}
			}
			mediaOf := func(person uuid.UUID) []repository.MediaReadModel {
				t.Helper()
				items, _, err := st.read.ListMediaForEntity(ctx, "person", person, repository.ListOptions{Limit: 100, BranchID: domain.MainBranchID})
				if err != nil || len(items) != 1 {
					t.Fatalf("media of %s = %+v, %v; want one item", person, items, err)
				}
				return items
			}
			kept, dropped := mediaOf(john.ID)[0], mediaOf(jane.ID)[0]
			residence := dropped.Places()[0]

			branch, err := h.CreateBranch(ctx, "research", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			if _, err := h.WithBranch(branch).MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: john.ID, MergedID: jane.ID, SurvivorVersion: john.Version, MergedVersion: jane.Version,
			}); err != nil {
				t.Fatalf("merge on the branch: %v", err)
			}
			if err := h.DeleteMedia(ctx, kept.ID, kept.Version, "duplicate"); err != nil {
				t.Fatalf("delete John's item on main: %v", err)
			}

			resolutions := map[uuid.UUID]command.MergeResolution{kept.ID: command.ResolveMain}
			_, err = h.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID, Resolutions: resolutions})
			var blocked *command.MergeBlockedError
			if !errors.As(err, &blocked) {
				t.Fatalf("MergeBranch error = %v, want *MergeBlockedError", err)
			}
			if len(blocked.Blockers) != 1 {
				t.Fatalf("blockers = %+v, want one", blocked.Blockers)
			}
			b := blocked.Blockers[0]
			if b.Kind != command.BlockerDroppedMediaLosesPlaces || b.StreamID != dropped.ID || b.ReferencedID != kept.ID ||
				b.SuggestedResolution != command.FixLeaveOut {
				t.Errorf("blocker = %+v, want the drop of Jane's item %s, referencing John's %s, fixed by leaving it out",
					b, dropped.ID, kept.ID)
			}
			if b.EntityName == b.ReferencedName {
				t.Errorf("blocker names the dropped and kept items both %q, want each told apart by its owner", b.EntityName)
			}

			resolutions[dropped.ID] = command.ResolveMain
			if _, err := h.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID, Resolutions: resolutions}); err != nil {
				t.Fatalf("MergeBranch leaving the drop out: %v", err)
			}
			item := mediaOf(john.ID)[0]
			if item.ID != dropped.ID || !slices.ContainsFunc(item.Places(), residence.Equal) {
				t.Errorf("John's item on main = %s with places %+v, want Jane's %s holding %+v",
					item.ID, item.Places(), dropped.ID, residence)
			}
		})
	}
}

// TestMergeBranch_BranchUploadIsNeverDropped runs the scenario of #2080 on
// every backend: on a branch, an item uploaded to Jane, then Jane merged into
// John, then John's item of the census group deleted on main and the branch
// merged with main's side for it. A branch cannot put an item in a media
// group (LinkMedia is main-only and an import writes main), so the person
// merge moves the upload to John instead of dropping it, and it lands on main
// on John. Only the census item main had is dropped, and #2079's
// BlockerDroppedMediaLosesPlaces covers it.
func TestMergeBranch_BranchUploadIsNeverDropped(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergePlacesGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			var john, jane repository.PersonReadModel
			for _, p := range persons {
				switch p.GivenName {
				case "John":
					john = p
				case "Jane":
					jane = p
				}
			}
			mediaOf := func(person uuid.UUID, branchID domain.BranchID) []repository.MediaReadModel {
				t.Helper()
				items, _, err := st.read.ListMediaForEntity(ctx, "person", person, repository.ListOptions{Limit: 100, BranchID: branchID})
				if err != nil {
					t.Fatalf("media of %s: %v", person, err)
				}
				return items
			}
			johnMedia, janeMedia := mediaOf(john.ID, domain.MainBranchID), mediaOf(jane.ID, domain.MainBranchID)
			if len(johnMedia) != 1 || len(janeMedia) != 1 {
				t.Fatalf("fixture media = John %d, Jane %d items; want one each", len(johnMedia), len(janeMedia))
			}
			kept, dropped := johnMedia[0], janeMedia[0]

			branch, err := h.CreateBranch(ctx, "research", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			bh := h.WithBranch(branch)
			upload, err := bh.UploadMedia(ctx, command.UploadMediaInput{
				EntityType: "person", EntityID: jane.ID, Title: "Portrait", MediaType: "photo",
				Filename: "jane.png", FileData: parityPNG(t),
			})
			if err != nil {
				t.Fatalf("upload on the branch: %v", err)
			}
			if _, err := bh.LinkMedia(ctx, command.LinkMediaInput{ID: kept.ID, EntityType: "person", EntityID: jane.ID}); !errors.Is(err, command.ErrMediaLinkNotBranchScoped) {
				t.Fatalf("LinkMedia on the branch = %v, want ErrMediaLinkNotBranchScoped", err)
			}
			if _, err := bh.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: john.ID, MergedID: jane.ID, SurvivorVersion: john.Version, MergedVersion: jane.Version,
			}); err != nil {
				t.Fatalf("merge on the branch: %v", err)
			}
			onBranch, err := st.read.GetMedia(ctx, domain.BranchID(branch.ID), upload.ID)
			if err != nil || onBranch == nil || onBranch.EntityID != john.ID || onBranch.GroupID != nil {
				t.Fatalf("upload on the branch after the merge = %+v, %v; want it moved to John, in no group", onBranch, err)
			}
			if err := h.DeleteMedia(ctx, kept.ID, kept.Version, "duplicate"); err != nil {
				t.Fatalf("delete John's item on main: %v", err)
			}

			resolutions := map[uuid.UUID]command.MergeResolution{kept.ID: command.ResolveMain}
			_, err = h.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID, Resolutions: resolutions})
			var blocked *command.MergeBlockedError
			if !errors.As(err, &blocked) {
				t.Fatalf("MergeBranch error = %v, want *MergeBlockedError", err)
			}
			if len(blocked.Blockers) != 1 {
				t.Fatalf("MergeBranch blockers = %+v, want one, on the drop of the census item main had, %s", blocked.Blockers, dropped.ID)
			}
			for _, b := range blocked.Blockers {
				if b.Kind != command.BlockerDroppedMediaLosesPlaces || b.StreamID != dropped.ID {
					t.Errorf("blocker = %+v, want only %s on the drop of the census item main had, %s", b, command.BlockerDroppedMediaLosesPlaces, dropped.ID)
				}
			}
			resolutions[dropped.ID] = command.ResolveMain
			if _, err := h.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID, Resolutions: resolutions}); err != nil {
				t.Fatalf("MergeBranch leaving the drop out: %v", err)
			}
			got, err := st.read.GetMedia(ctx, domain.MainBranchID, upload.ID)
			if err != nil || got == nil || got.EntityID != john.ID {
				t.Errorf("upload on main = %+v, %v; want it on John", got, err)
			}
			if n := len(mediaOf(john.ID, domain.MainBranchID)); n != 2 {
				t.Errorf("John's media on main = %d items, want the upload and Jane's census item", n)
			}
		})
	}
}
