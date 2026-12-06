package api

import (
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// An item's other places and a file's MEDI phrase reach the API (#1973,
// #1976); an item with one place has no more_places.
func TestConvertMediaReadModelToGenerated_PlacesAndPhrase(t *testing.T) {
	fact, citation := uuid.New(), uuid.New()
	m := repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: uuid.New(), Title: "Register",
		Files: []domain.MediaFile{{Path: "register.jpg", MediaType: "OTHER", MediaPhrase: "image"}},
		MorePlaces: []domain.MediaPlace{
			{FactType: domain.FactPersonBirth, FactID: &fact},
			{CitationID: &citation},
		},
	}
	got := convertMediaReadModelToGenerated(m)
	if got.Files == nil || len(*got.Files) != 1 || (*got.Files)[0].MediaPhrase == nil || *(*got.Files)[0].MediaPhrase != "image" {
		t.Errorf("files = %+v, want the MEDI phrase image", got.Files)
	}
	if got.MorePlaces == nil || len(*got.MorePlaces) != 2 {
		t.Fatalf("more_places = %+v, want 2", got.MorePlaces)
	}
	birth, cited := (*got.MorePlaces)[0], (*got.MorePlaces)[1]
	if birth.FactType == nil || *birth.FactType != FactTypePersonBirth || birth.FactId == nil || *birth.FactId != fact || birth.CitationId != nil {
		t.Errorf("more_places[0] = %+v, want the birth %s", birth, fact)
	}
	if cited.FactType != nil || cited.FactId != nil || cited.CitationId == nil || *cited.CitationId != citation {
		t.Errorf("more_places[1] = %+v, want the citation %s", cited, citation)
	}

	m.MorePlaces = nil
	if got := convertMediaReadModelToGenerated(m); got.MorePlaces != nil {
		t.Errorf("more_places = %+v, want none", *got.MorePlaces)
	}
}
