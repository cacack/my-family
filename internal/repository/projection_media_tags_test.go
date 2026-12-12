package repository_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TestProjector_MediaTagsReplay checks, on every backend, that the tag
// events as stored and decoded from the log build the tags ADR-015 §2 says,
// and that replaying the same log into an empty read model builds the same
// tags again.
func TestProjector_MediaTagsReplay(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
			var log []repository.StoredEvent
			versions := map[uuid.UUID]int64{}
			record := func(stream uuid.UUID, event domain.Event) {
				t.Helper()
				versions[stream]++
				stored, err := repository.EncodeEvent(stream, "test", event, versions[stream], int64(len(log)+1))
				if err != nil {
					t.Fatalf("EncodeEvent %s: %v", event.EventType(), err)
				}
				log = append(log, stored)
			}
			tagCreated := func(media uuid.UUID, person *uuid.UUID, left int) domain.MediaTagCreated {
				e := domain.NewMediaTagCreated(domain.NewMediaTag(media, person, left, 0, nil, nil))
				at = at.Add(time.Minute)
				e.Timestamp = at
				return e
			}

			ada, bea, cal := domain.NewPerson("Ada", "Lee"), domain.NewPerson("Bea", "Lee"), domain.NewPerson("Cal", "Lee")
			for _, p := range []*domain.Person{ada, bea, cal} {
				record(p.ID, domain.NewPersonCreated(p))
			}
			photo := domain.NewMedia("Group", "person", ada.ID)
			record(photo.ID, domain.NewMediaCreated(photo))
			calsPhoto := domain.NewMedia("Cal", "person", cal.ID)
			record(calsPhoto.ID, domain.NewMediaCreated(calsPhoto))

			onBea, onCal, face := tagCreated(photo.ID, &bea.ID, 0), tagCreated(photo.ID, &cal.ID, 1), tagCreated(photo.ID, nil, 2)
			onCalsPhoto := tagCreated(calsPhoto.ID, &ada.ID, 0)
			for _, e := range []domain.MediaTagCreated{onBea, onCal, face, onCalsPhoto} {
				record(e.TagID, e)
			}
			record(face.TagID, domain.NewMediaTagUpdated(face.TagID, map[string]any{"person_id": cal.ID.String(), "width": 3}))
			record(onBea.TagID, domain.NewMediaTagDeleted(onBea.TagID, ""))
			// Merging Cal into Ada moves Cal's tags; then deleting Ada leaves
			// them unknown faces and takes her photo of Cal.
			merge := domain.NewPersonMerged(ada.ID, cal.ID, map[string]any{}, map[string]any{}, nil, nil, nil, nil, []uuid.UUID{calsPhoto.ID})
			merge.TransferredTagIDs = []uuid.UUID{onCal.TagID, face.TagID}
			record(ada.ID, merge)

			replay := func(t *testing.T) repository.ReadModelStore {
				t.Helper()
				store := open(t)
				projector := repository.NewProjector(store, nil)
				for i := range log {
					decoded, err := log[i].DecodeEvent()
					if err != nil {
						t.Fatalf("DecodeEvent %s: %v", log[i].EventType, err)
					}
					if err := projector.Project(ctx, decoded, log[i].Version, domain.MainBranchID); err != nil {
						t.Fatalf("Project %s: %v", log[i].EventType, err)
					}
				}
				return store
			}
			list := func(t *testing.T, store repository.ReadModelStore) []repository.MediaTagReadModel {
				t.Helper()
				tags, err := store.ListMediaTagsForMedia(ctx, domain.MainBranchID, photo.ID)
				if err != nil {
					t.Fatalf("ListMediaTagsForMedia: %v", err)
				}
				return tags
			}

			first := replay(t)
			tags := list(t, first)
			if len(tags) != 2 || tags[0].ID != onCal.TagID || tags[1].ID != face.TagID {
				t.Fatalf("tags = %+v, want Cal's and the face, both now Ada's", tags)
			}
			for _, tag := range tags {
				if tag.PersonID == nil || *tag.PersonID != ada.ID {
					t.Errorf("tag %s person = %v, want Ada after the merge", tag.ID, tag.PersonID)
				}
			}
			if tags[1].Width == nil || *tags[1].Width != 3 || tags[1].Version != 2 {
				t.Errorf("face tag = %+v, want width 3 at version 2", tags[1])
			}
			if tags, err := first.ListMediaTagsForPerson(ctx, domain.MainBranchID, cal.ID); err != nil || len(tags) != 0 {
				t.Errorf("Cal's tags after the merge = %+v, %v; want none", tags, err)
			}

			record(ada.ID, domain.NewPersonDeleted(ada.ID, ""))
			second := replay(t)
			after := list(t, second)
			if len(after) != 0 {
				t.Errorf("tags after Ada's delete = %+v, want none: her photo went with her", after)
			}
			if got, err := second.GetMediaTag(ctx, domain.MainBranchID, onCalsPhoto.TagID); err != nil || got != nil {
				t.Errorf("tag on Cal's photo, Ada's by the merge, = %+v, %v; want deleted with it", got, err)
			}

			again := replay(t)
			normalize := func(tags []repository.MediaTagReadModel) []repository.MediaTagReadModel {
				for i := range tags {
					tags[i].CreatedAt, tags[i].UpdatedAt = tags[i].CreatedAt.UTC(), tags[i].UpdatedAt.UTC()
				}
				return tags
			}
			if a, b := normalize(list(t, second)), normalize(list(t, again)); !reflect.DeepEqual(a, b) {
				t.Errorf("replay differs: %+v vs %+v", a, b)
			}
		})
	}
}
