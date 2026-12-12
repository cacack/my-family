package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Photo tags (ADR-015, #1844), on every backend (DB-001).

// tagsPath is the tag list of a photo.
func tagsPath(mediaID string) string { return "/api/v1/media/" + mediaID + "/tags" }

// listTags lists a photo's tags on the given scope over HTTP.
func listTags(t *testing.T, server *api.Server, mediaID, branchID string) []map[string]any {
	t.Helper()
	resp := mustDo(t, server, http.MethodGet, scoped(tagsPath(mediaID), branchID), "", http.StatusOK)
	var tags []map[string]any
	for _, item := range jsonArray(t, resp, "items") {
		tags = append(tags, item.(map[string]any))
	}
	return tags
}

// TestMediaTags_API drives create, list, update and delete over HTTP, with
// the refusals of a box outside the image and a person that does not exist.
func TestMediaTags_API(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			st := backend.setup(t)
			server := newServer(t, st)
			ada := createPerson(t, server, "Ada", "Lovelace")
			charles := createPerson(t, server, "Charles", "Babbage")
			photo := uploadMedia(t, st, "", ada, "Group", testPNG(t, 1)) // 8x8 pixels

			created := mustDo(t, server, http.MethodPost, tagsPath(photo),
				fmt.Sprintf(`{"person_id":%q,"left":1,"top":2,"width":3,"height":4}`, ada), http.StatusCreated)
			tagID := mustString(t, created, "id")
			if created["person_name"] != "Ada Lovelace" || created["media_id"] != photo || created["version"] != float64(1) {
				t.Errorf("created tag = %v, want Ada's on the photo at version 1", created)
			}
			unknown := mustDo(t, server, http.MethodPost, tagsPath(photo), `{"left":5,"top":5}`, http.StatusCreated)
			if _, named := unknown["person_id"]; named {
				t.Errorf("unknown face = %v, want no person_id", unknown)
			}

			tags := listTags(t, server, photo, "")
			if len(tags) != 2 || tags[0]["id"] != tagID || tags[1]["id"] != unknown["id"] {
				t.Fatalf("tags = %v, want Ada's then the unknown face", tags)
			}

			// Move the box and change the person; clear the height.
			updated := mustDo(t, server, http.MethodPut, tagsPath(photo)+"/"+tagID,
				fmt.Sprintf(`{"person_id":%q,"left":2,"height":null,"version":1}`, charles), http.StatusOK)
			if updated["person_name"] != "Charles Babbage" || updated["left"] != float64(2) ||
				updated["top"] != float64(2) || updated["width"] != float64(3) || updated["height"] != nil || updated["version"] != float64(2) {
				t.Errorf("updated tag = %v, want Charles at (2,2) 3 wide, to the bottom edge, version 2", updated)
			}
			mustDo(t, server, http.MethodPut, tagsPath(photo)+"/"+tagID, `{"left":3,"version":1}`, http.StatusConflict)

			// Refusals: a box outside the 8x8 image, a person that does not exist.
			for _, body := range []string{
				`{"left":8,"top":0}`,
				`{"left":0,"top":0,"width":9}`,
				`{"left":4,"top":4,"height":5}`,
				`{"left":-1,"top":0}`,
				fmt.Sprintf(`{"person_id":%q,"left":0,"top":0}`, uuid.New()),
			} {
				mustDo(t, server, http.MethodPost, tagsPath(photo), body, http.StatusBadRequest)
			}
			mustDo(t, server, http.MethodPut, tagsPath(photo)+"/"+tagID, `{"top":8,"version":2}`, http.StatusBadRequest)
			mustDo(t, server, http.MethodPut, tagsPath(photo)+"/"+tagID,
				fmt.Sprintf(`{"person_id":%q,"version":2}`, uuid.New()), http.StatusBadRequest)
			mustDo(t, server, http.MethodPost, tagsPath(uuid.NewString()), `{"left":0,"top":0}`, http.StatusNotFound)
			mustDo(t, server, http.MethodGet, tagsPath(uuid.NewString()), "", http.StatusNotFound)

			// A tag is addressed under its own photo only.
			other := uploadMedia(t, st, "", ada, "Other", testPNG(t, 2))
			mustDo(t, server, http.MethodPut, tagsPath(other)+"/"+tagID, `{"left":1,"version":2}`, http.StatusNotFound)
			mustDo(t, server, http.MethodDelete, tagsPath(other)+"/"+tagID+"?version=2", "", http.StatusNotFound)

			mustDo(t, server, http.MethodDelete, tagsPath(photo)+"/"+tagID+"?version=1", "", http.StatusConflict)
			mustDo(t, server, http.MethodDelete, tagsPath(photo)+"/"+tagID+"?version=2", "", http.StatusNoContent)
			if tags := listTags(t, server, photo, ""); len(tags) != 1 || tags[0]["id"] != unknown["id"] {
				t.Errorf("tags after delete = %v, want only the unknown face", tags)
			}
			mustDo(t, server, http.MethodDelete, tagsPath(photo)+"/"+tagID+"?version=2", "", http.StatusNotFound)
		})
	}
}

// TestMediaTags_Deletes shows ADR-015 §2's deletes: a person's delete leaves
// their tags as unknown faces, except on a photo they own, which goes with
// every tag on it; a photo's delete removes its tags.
func TestMediaTags_Deletes(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			server := newServer(t, st)
			ada := createPerson(t, server, "Ada", "Lovelace")
			charles := createPerson(t, server, "Charles", "Babbage")
			adasPhoto := uploadMedia(t, st, "", ada, "Ada's", testPNG(t, 1))
			charlesPhoto := uploadMedia(t, st, "", charles, "Charles's", testPNG(t, 2))
			tag := func(photo, person string) string {
				return mustString(t, mustDo(t, server, http.MethodPost, tagsPath(photo),
					fmt.Sprintf(`{"person_id":%q,"left":0,"top":0}`, person), http.StatusCreated), "id")
			}
			charlesOnAdas := tag(adasPhoto, charles)
			adaOnCharles := tag(charlesPhoto, ada)
			tag(charlesPhoto, charles)

			mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/persons/%s?version=%d", charles,
				entityVersion(t, server, "/api/v1/persons/"+charles, "")), "", http.StatusNoContent)

			tags := listTags(t, server, adasPhoto, "")
			if len(tags) != 1 || tags[0]["id"] != charlesOnAdas || tags[0]["person_id"] != nil {
				t.Errorf("tags on Ada's photo = %v, want Charles's tag kept as an unknown face", tags)
			}
			mustDo(t, server, http.MethodGet, tagsPath(charlesPhoto), "", http.StatusNotFound)
			if row, err := st.read.GetMediaTag(ctx, domain.MainBranchID, uuid.MustParse(adaOnCharles)); err != nil || row != nil {
				t.Errorf("Ada's tag on Charles's photo = %+v, %v; want deleted with the photo", row, err)
			}

			mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/media/%s?version=%d", adasPhoto,
				entityVersion(t, server, "/api/v1/media/"+adasPhoto, "")), "", http.StatusNoContent)
			if row, err := st.read.GetMediaTag(ctx, domain.MainBranchID, uuid.MustParse(charlesOnAdas)); err != nil || row != nil {
				t.Errorf("tag on the deleted photo = %+v, %v; want deleted with it", row, err)
			}
			if tags, err := st.read.ListMediaTagsForPerson(ctx, domain.MainBranchID, uuid.MustParse(ada)); err != nil || len(tags) != 0 {
				t.Errorf("Ada's tags = %+v, %v; want none left", tags, err)
			}
		})
	}
}

// TestMediaTags_Branch shows a tag made on a research branch unseen on main
// until the branch is merged (ADR-005).
func TestMediaTags_Branch(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			st := backend.setup(t)
			server := newServer(t, st)
			ada := createPerson(t, server, "Ada", "Lovelace")
			photo := uploadMedia(t, st, "", ada, "Portrait", testPNG(t, 1))
			mainTag := mustString(t, mustDo(t, server, http.MethodPost, tagsPath(photo), `{"left":0,"top":0}`, http.StatusCreated), "id")
			branch := createBranch(t, server, "who is in the portrait")

			branchTag := mustString(t, mustDo(t, server, http.MethodPost, scoped(tagsPath(photo), branch),
				fmt.Sprintf(`{"person_id":%q,"left":1,"top":1}`, ada), http.StatusCreated), "id")
			mustDo(t, server, http.MethodPut, scoped(tagsPath(photo)+"/"+mainTag, branch),
				fmt.Sprintf(`{"person_id":%q,"version":1}`, ada), http.StatusOK)

			if tags := listTags(t, server, photo, branch); len(tags) != 2 || tags[0]["person_id"] != ada || tags[1]["id"] != branchTag {
				t.Errorf("branch tags = %v, want main's tag naming Ada, then the branch's", tags)
			}
			if tags := listTags(t, server, photo, ""); len(tags) != 1 || tags[0]["id"] != mainTag || tags[0]["person_id"] != nil {
				t.Fatalf("main tags before the merge = %v, want only main's unknown face", tags)
			}

			mustDo(t, server, http.MethodPost, mergePath(branch), `{}`, http.StatusOK)
			tags := listTags(t, server, photo, "")
			if len(tags) != 2 || tags[0]["person_id"] != ada || tags[1]["id"] != branchTag || tags[1]["person_name"] != "Ada Lovelace" {
				t.Errorf("main tags after the merge = %v, want both tags naming Ada", tags)
			}
		})
	}
}

// TestMediaTags_ReplayRebuildsTheSameTags proves every tag change is an event:
// a rebuild from the log alone gives the same tags, on main and on a branch.
func TestMediaTags_ReplayRebuildsTheSameTags(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			person := func(given string) uuid.UUID {
				res, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: given, Surname: "Example"})
				if err != nil {
					t.Fatalf("create %s: %v", given, err)
				}
				return res.ID
			}
			ada, charles, mary := person("Ada"), person("Charles"), person("Mary")
			photo := func(owner uuid.UUID) uuid.UUID {
				return uuid.MustParse(uploadMedia(t, st, "", owner.String(), "Photo", testPNG(t, 3)))
			}
			group, charlesPhoto := photo(ada), photo(charles)
			newTag := func(media uuid.UUID, p *uuid.UUID, left int) *command.CreateMediaTagResult {
				res, err := h.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: media, PersonID: p, Left: left, Top: 1})
				if err != nil {
					t.Fatalf("create tag: %v", err)
				}
				return res
			}
			moved := newTag(group, &mary, 0)
			newTag(group, &charles, 1)
			removed := newTag(group, nil, 2)
			newTag(charlesPhoto, &ada, 3)
			width := 2
			if _, err := h.UpdateMediaTag(ctx, command.UpdateMediaTagInput{
				ID: moved.ID, PersonID: command.Clear[uuid.UUID](), Left: &width, Width: command.Set(width), Version: moved.Version,
			}); err != nil {
				t.Fatalf("update tag: %v", err)
			}
			if err := h.DeleteMediaTag(ctx, removed.ID, removed.Version, ""); err != nil {
				t.Fatalf("delete tag: %v", err)
			}
			branch, err := h.CreateBranch(ctx, "research", "")
			if err != nil {
				t.Fatalf("create branch: %v", err)
			}
			if _, err := h.WithBranch(branch).CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: group, PersonID: &ada, Left: 4, Top: 4}); err != nil {
				t.Fatalf("branch tag: %v", err)
			}
			// Charles's delete takes his photo and its tag, and leaves his tag
			// on the group photo an unknown face.
			charlesRow, err := st.read.GetPerson(ctx, domain.MainBranchID, charles)
			if err != nil || charlesRow == nil {
				t.Fatalf("get Charles: %v", err)
			}
			if err := h.DeletePerson(ctx, command.DeletePersonInput{ID: charles, Version: charlesRow.Version}); err != nil {
				t.Fatalf("delete Charles: %v", err)
			}

			dump := func() map[string][]repository.MediaTagReadModel {
				t.Helper()
				out := map[string][]repository.MediaTagReadModel{}
				for scope, branchID := range map[string]domain.BranchID{"main": domain.MainBranchID, "branch": domain.BranchID(branch.ID)} {
					for _, media := range []uuid.UUID{group, charlesPhoto} {
						tags, err := st.read.ListMediaTagsForMedia(ctx, branchID, media)
						if err != nil {
							t.Fatalf("list tags: %v", err)
						}
						for i := range tags { // times differ in precision by backend, not by rebuild
							tags[i].CreatedAt, tags[i].UpdatedAt = tags[i].CreatedAt.UTC(), tags[i].UpdatedAt.UTC()
						}
						out[scope+"/"+media.String()] = tags
					}
				}
				return out
			}
			before := dump()
			if got := before["main/"+group.String()]; len(got) != 2 || got[0].PersonID != nil || got[0].Left != 2 || *got[0].Width != 2 || got[1].PersonID != nil {
				t.Fatalf("main tags on the group photo = %+v, want the moved unknown face, then Charles's as an unknown face", got)
			}
			if got := before["branch/"+group.String()]; len(got) != 3 {
				t.Fatalf("branch tags on the group photo = %+v, want main's two and the branch's", got)
			}
			if got := before["main/"+charlesPhoto.String()]; len(got) != 0 {
				t.Fatalf("tags on Charles's photo = %+v, want none", got)
			}

			if _, err := repository.RebuildReadModel(ctx, st.events, st.read, st.branches, st.snapshots); err != nil {
				t.Fatalf("rebuild: %v", err)
			}
			if after := dump(); !reflect.DeepEqual(before, after) {
				t.Errorf("tags after rebuild = %+v\nwant %+v", after, before)
			}
		})
	}
}
