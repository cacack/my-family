package repository_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TestProjector_MediaMorePlaces checks, on every backend, that an item's other
// places and a file's MEDI phrase survive a stored MediaCreated and a read
// back (#1973, #1976), and that a person merge moves a place on the merged
// person's record birth to the survivor's, as it does the first place.
func TestProjector_MediaMorePlaces(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			readStore := open(t)
			ctx := context.Background()
			projector := repository.NewProjector(readStore, nil)
			project := func(t *testing.T, event domain.Event, version int64) {
				t.Helper()
				stored, err := repository.EncodeEvent(uuid.New(), "test", event, version, 1)
				if err != nil {
					t.Fatalf("EncodeEvent %s: %v", event.EventType(), err)
				}
				decoded, err := stored.DecodeEvent()
				if err != nil {
					t.Fatalf("DecodeEvent %s: %v", event.EventType(), err)
				}
				if err := projector.Project(ctx, decoded, version, domain.MainBranchID); err != nil {
					t.Fatalf("Project %s: %v", event.EventType(), err)
				}
			}
			getMedia := func(t *testing.T, id uuid.UUID) *repository.MediaReadModel {
				t.Helper()
				got, err := readStore.GetMedia(ctx, domain.MainBranchID, id)
				if err != nil || got == nil {
					t.Fatalf("GetMedia = %v, %v", got, err)
				}
				return got
			}

			survivor := domain.NewPerson("Ann", "Lee")
			merged := domain.NewPerson("Anne", "Lee")
			project(t, domain.NewPersonCreated(survivor), 1)
			project(t, domain.NewPersonCreated(merged), 1)

			citation, event := uuid.New(), uuid.New()
			item := domain.NewMedia("Register", "person", merged.ID)
			item.Files = []domain.MediaFile{{Path: "register.jpg", Format: "image/jpeg", MediaType: "OTHER", MediaPhrase: "image"}}
			item.MorePlaces = []domain.MediaPlace{
				{CitationID: &citation},
				{FactType: domain.FactPersonBirth, FactID: &merged.ID},
				{FactType: domain.FactPersonResidence, FactID: &event},
			}
			if err := item.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			project(t, domain.NewMediaCreated(item), 1)

			got := getMedia(t, item.ID)
			if !reflect.DeepEqual(got.MorePlaces, item.MorePlaces) {
				t.Errorf("MorePlaces = %+v, want %+v", got.MorePlaces, item.MorePlaces)
			}
			if len(got.Files) != 1 || got.Files[0].MediaPhrase != "image" {
				t.Errorf("Files = %+v, want the MEDI phrase image", got.Files)
			}
			if places := got.Places(); len(places) != 4 || !places[0].Equal(domain.MediaPlace{}) {
				t.Errorf("Places = %+v, want the record, then MorePlaces", places)
			}

			project(t, domain.NewPersonMerged(survivor.ID, merged.ID, map[string]any{}, map[string]any{},
				nil, nil, nil, nil, []uuid.UUID{item.ID}), 2)
			want := []domain.MediaPlace{item.MorePlaces[0], {FactType: domain.FactPersonBirth, FactID: &survivor.ID}, item.MorePlaces[2]}
			if got := getMedia(t, item.ID); got.EntityID != survivor.ID || !reflect.DeepEqual(got.MorePlaces, want) {
				t.Errorf("after merge: owner %s, MorePlaces %+v; want %s, %+v", got.EntityID, got.MorePlaces, survivor.ID, want)
			}
		})
	}
}
