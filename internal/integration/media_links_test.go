package integration_test

import (
	"bytes"
	"context"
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
// group, which still shows the file the merged person's item stored, the
// gallery lists it once, a replay of the log agrees, and a GEDCOM export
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
			var jane repository.PersonReadModel
			for _, p := range persons {
				if p.GivenName == "Jane" {
					jane = p
				}
			}
			john, err := st.read.GetPerson(ctx, domain.MainBranchID, up.EntityID)
			if err != nil || john == nil {
				t.Fatalf("get John: %v, %v", john, err)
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
