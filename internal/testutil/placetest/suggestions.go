package placetest

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// RunPlaceSuggestions is the #1741 scenario: the places ListPlaces returns,
// with the rows of place_dismissals, give the same suggestions on every
// store. A viewer is never offered a pair with a place only hidden records
// name; PlaceSuggestionDismissed is projected into place_dismissals once,
// however often it is applied, and the pair is not offered again; an aliased
// pair is not offered (ADR-009 §3, §10). store must start empty.
func RunPlaceSuggestions(t *testing.T, store repository.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	main := domain.MainBranchID
	now := time.Now().UTC().Truncate(time.Second)
	for _, p := range []struct {
		name, birth string
		dead        bool
	}{
		{"Ann", "Köln, Germany", true},
		{"Bob", "Koln, Germany", true},
		{"Cy", "New  York, NY", true},
		{"Dee", "New York, NY", true},
		{"Ed", "New York, NY", true},
		{"Eve", "Boston, MA", true},
		{"Fay", "Boston, ME", true},
		{"Liv", "Bóston, MA", false},
	} {
		if err := store.SavePerson(ctx, main, &repository.PersonReadModel{
			ID: uuid.New(), GivenName: p.name, Surname: "Suggest", FullName: p.name + " Suggest",
			BirthPlace: p.birth, DeathEvidence: p.dead, Version: 1, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("SavePerson(%s): %v", p.name, err)
		}
	}

	everyone := []string{
		"new  york,ny -> new york,ny (3, spaces)",
		"bóston,ma -> boston,ma (2, accents)",
		"köln,germany -> koln,germany (2, accents)",
	}
	checkSuggestions(t, store, "for everyone", repository.Privacy{}, everyone)
	// Liv is living, so a viewer sees no "Bóston, MA" to pair.
	viewer := repository.Privacy{HideLiving: true, LivingCutoff: time.Now()}
	checkSuggestions(t, store, "for a viewer", viewer, []string{everyone[0], everyone[2]})

	projector := repository.NewProjector(store, nil)
	koln, kolnAccent := "koln,germany", "köln,germany"
	dismissed := domain.NewPlaceSuggestionDismissed(kolnAccent, "Köln, Germany", koln, "Koln, Germany",
		repository.PlaceID(kolnAccent), repository.PlaceID(koln))
	for version := int64(1); version <= 2; version++ {
		if err := projector.Project(ctx, dismissed, version, main); err != nil {
			t.Fatalf("project PlaceSuggestionDismissed: %v", err)
		}
	}
	if got, err := store.ListPlaceDismissals(ctx); err != nil ||
		!reflect.DeepEqual(got, []repository.PlaceDismissalReadModel{{Key: koln, OtherKey: kolnAccent}}) {
		t.Errorf("ListPlaceDismissals = %+v (err %v), want the one pair in key order", got, err)
	}
	if facts, err := store.GetPlaceFacts(ctx, repository.PlaceID(kolnAccent)); err != nil || facts == nil || facts.Version != 2 {
		t.Errorf("GetPlaceFacts(Köln) = %+v (err %v), want version 2", facts, err)
	}
	checkSuggestions(t, store, "after a dismissal", repository.Privacy{}, everyone[:2])

	if err := projector.Project(ctx, domain.NewPlaceAliased("new  york,ny", "New  York, NY", "new york,ny", "New York, NY",
		repository.PlaceID("new  york,ny"), repository.PlaceID("new york,ny")), 1, main); err != nil {
		t.Fatalf("project PlaceAliased: %v", err)
	}
	checkSuggestions(t, store, "after an alias", repository.Privacy{}, everyone[1:2])
}

// checkSuggestions compares the suggestions over ListPlaces on main under
// privacy, written "place -> target (count, reasons)", with want.
func checkSuggestions(t *testing.T, store repository.ReadModelStore, when string, privacy repository.Privacy, want []string) {
	t.Helper()
	ctx := context.Background()
	places, err := store.ListPlaces(ctx, domain.MainBranchID, privacy)
	if err != nil {
		t.Fatalf("ListPlaces %s: %v", when, err)
	}
	dismissals, err := store.ListPlaceDismissals(ctx)
	if err != nil {
		t.Fatalf("ListPlaceDismissals %s: %v", when, err)
	}
	var got []string
	for _, s := range repository.PlaceSuggestions(places, dismissals) {
		got = append(got, fmt.Sprintf("%s -> %s (%d, %s)", s.Place.Key, s.Target.Key, s.Count, strings.Join(s.Reasons, "+")))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("suggestions %s =\n  %q\nwant\n  %q", when, got, want)
	}
}
