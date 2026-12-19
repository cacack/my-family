package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// TestRollbackMedia_RestoresMergeDroppedItem merges Jane into John on every
// backend, which drops Jane's item of their shared media group, then rolls
// the dropped item back to before the merge (#2077): the item comes back
// owned by John with its places and tags (Jane's tag now naming John), the
// item the merge kept keeps what it took, a replay of the log agrees, and the
// item's stream only gained events.
func TestRollbackMedia_RestoresMergeDroppedItem(t *testing.T) {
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
			personMedia := func(person uuid.UUID) []repository.MediaReadModel {
				t.Helper()
				items, _, err := st.read.ListMediaForEntity(ctx, "person", person, repository.ListOptions{Limit: 100, BranchID: domain.MainBranchID})
				if err != nil || len(items) != 1 {
					t.Fatalf("media of %s = %+v, %v; want one item", person, items, err)
				}
				return items
			}
			johnItem, janeItem := personMedia(john.ID)[0], personMedia(jane.ID)[0]
			janePlaces := janeItem.Places()
			for _, tag := range []struct {
				person *uuid.UUID
				left   int
			}{{&jane.ID, 5}, {nil, 30}} {
				if _, err := h.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: janeItem.ID, PersonID: tag.person, Left: tag.left, Top: tag.left}); err != nil {
					t.Fatalf("tag: %v", err)
				}
			}
			before, err := st.events.ReadStream(ctx, janeItem.ID)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: john.ID, MergedID: jane.ID, SurvivorVersion: john.Version, MergedVersion: jane.Version,
			}); err != nil {
				t.Fatalf("merge: %v", err)
			}
			kept := personMedia(john.ID)[0]
			if kept.ID != johnItem.ID {
				t.Fatalf("John's item after the merge = %s, want his own %s", kept.ID, johnItem.ID)
			}
			keptTags, err := st.read.ListMediaTagsForMedia(ctx, domain.MainBranchID, kept.ID)
			if err != nil || len(keptTags) != 2 {
				t.Fatalf("kept item tags = %+v, %v; want the two it took", keptTags, err)
			}

			points, err := query.NewRollbackService(st.events, st.read).GetRestorePoints(ctx, "Media", janeItem.ID, 20, 0)
			if err != nil {
				t.Fatalf("restore points: %v", err)
			}
			for _, p := range points.RestorePoints {
				if p.IsRestorable != !p.IsCurrent {
					t.Errorf("restore point %+v: restorable = %v, want every version before the delete", p, p.IsRestorable)
				}
			}

			deleteVersion := before[len(before)-1].Version + 1
			res, err := h.RollbackMedia(ctx, janeItem.ID, deleteVersion-1)
			if err != nil {
				t.Fatalf("RollbackMedia: %v", err)
			}
			if res.NewVersion != deleteVersion+1 {
				t.Errorf("new version = %d, want %d (the restore after the delete)", res.NewVersion, deleteVersion+1)
			}

			// The item's earlier events are unchanged and its stream only gained.
			after, err := st.events.ReadStream(ctx, janeItem.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(before)+2 {
				t.Fatalf("stream has %d events, want the %d before plus the delete and the restore", len(after), len(before))
			}
			for i, e := range before {
				if after[i].ID != e.ID || after[i].Version != e.Version || string(after[i].Data) != string(e.Data) {
					t.Errorf("event %d changed: %+v, want %+v", i, after[i], e)
				}
			}
			if after[len(after)-2].EventType != "MediaDeleted" || after[len(after)-1].EventType != "MediaRestored" {
				t.Errorf("last events = %s, %s; want MediaDeleted, MediaRestored", after[len(after)-2].EventType, after[len(after)-1].EventType)
			}

			// John's record place under Jane's is his; her residence moved with her.
			wantPlaces := make([]domain.MediaPlace, len(janePlaces))
			for i, p := range janePlaces {
				if p.FactID != nil && *p.FactID == jane.ID {
					p.FactID = &john.ID
				}
				wantPlaces[i] = p
			}
			checkRestored := func(t *testing.T, rs repository.ReadModelStore) {
				t.Helper()
				m, err := rs.GetMedia(ctx, domain.MainBranchID, janeItem.ID)
				if err != nil || m == nil {
					t.Fatalf("restored item = %v, %v", m, err)
				}
				if m.EntityID != john.ID || m.Title != janeItem.Title || m.GroupID == nil || *m.GroupID != *janeItem.GroupID {
					t.Errorf("restored item = %+v, want John's, with its title and group", m)
				}
				if got := m.Places(); !slices.EqualFunc(got, wantPlaces, domain.MediaPlace.Equal) {
					t.Errorf("restored places = %+v, want %+v", got, wantPlaces)
				}
				tags, err := rs.ListMediaTagsForMedia(ctx, domain.MainBranchID, janeItem.ID)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, tag := range tags {
					got = append(got, fmt.Sprint(tag.PersonID != nil && *tag.PersonID == john.ID, tag.PersonID == nil, tag.Left))
				}
				slices.Sort(got)
				if want := []string{"false true 30", "true false 5"}; !slices.Equal(got, want) {
					t.Errorf("restored tags (John, unknown, left) = %v, want %v", got, want)
				}
				// The kept item keeps the places and tags it took (ADR-015 §2).
				k, err := rs.GetMedia(ctx, domain.MainBranchID, kept.ID)
				if err != nil || k == nil || !slices.EqualFunc(k.Places(), kept.Places(), domain.MediaPlace.Equal) {
					t.Errorf("kept item = %+v, %v; want its places %+v", k, err, kept.Places())
				}
				if tags, err := rs.ListMediaTagsForMedia(ctx, domain.MainBranchID, kept.ID); err != nil || len(tags) != 2 {
					t.Errorf("kept item tags = %+v, %v; want the two it took", tags, err)
				}
			}
			checkRestored(t, st.read)
			fresh := backend.setup(t)
			replayLog(t, ctx, st.events, fresh.read)
			checkRestored(t, fresh.read)

			// The API reads the restored item and its tags.
			server := newServer(t, st)
			got := mustDo(t, server, http.MethodGet, "/api/v1/media/"+janeItem.ID.String(), "", http.StatusOK)
			if got["entity_id"] != john.ID.String() || got["title"] != janeItem.Title {
				t.Errorf("GET media = %v, want John's item titled %q", got, janeItem.Title)
			}
			tagList := mustDo(t, server, http.MethodGet, "/api/v1/media/"+janeItem.ID.String()+"/tags", "", http.StatusOK)
			if n := len(jsonArray(t, tagList, "items")); n != 2 {
				t.Errorf("GET media tags = %v, want 2", tagList)
			}
		})
	}
}
