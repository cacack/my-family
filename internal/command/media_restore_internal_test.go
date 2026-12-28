package command

import (
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TestRestoredItem: a restored item is its survivor's, a place on the merged
// person's record is on the survivor's, and any other place stays (#2077).
func TestRestoredItem(t *testing.T) {
	merged, survivor, event, citation := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	item := &repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: merged, Title: "Portrait", ProfilePhoto: true,
		FactType: domain.FactPersonBirth, FactID: &merged,
		MorePlaces: []domain.MediaPlace{
			{FactType: domain.FactPersonCensus, FactID: &event},
			{CitationID: &citation},
		},
		ExternalIDs: []domain.ExternalIdentifier{{Value: "a1", Type: domain.AncestryOIDType}},
		DateRaw:     "3 MAR 1910",
		Files:       []domain.MediaFile{{Format: "jpg", DeclaredSize: 423904, DeclaredWidth: 1242, DeclaredHeight: 2208}},
	}
	got := restoredItem(item, survivor)
	if got.EventType() != "MediaRestored" || got.EntityID != survivor || got.Title != "Portrait" || got.ProfilePhoto {
		t.Errorf("restored = %+v, want the survivor's Portrait, not a profile photo", got)
	}
	if !reflect.DeepEqual(got.ExternalIDs, item.ExternalIDs) || got.Date == nil || got.Date.Raw != item.DateRaw || !reflect.DeepEqual(got.Files, item.Files) {
		t.Errorf("restored = %+v, want the item's external IDs, date and files", got)
	}
	want := []domain.MediaPlace{
		{FactType: domain.FactPersonBirth, FactID: &survivor},
		{FactType: domain.FactPersonCensus, FactID: &event},
		{CitationID: &citation},
	}
	places := domain.MediaPlaces(domain.MediaPlace{FactType: got.FactType, FactID: got.FactID, CitationID: got.CitationID}, got.MorePlaces)
	if !slices.EqualFunc(places, want, domain.MediaPlace.Equal) {
		t.Errorf("places = %+v, want %+v", places, want)
	}
	if *item.FactID != merged {
		t.Errorf("item's own place changed to %s", *item.FactID)
	}
}
