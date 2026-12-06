package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// The life event list endpoints (#1620): the response shape, and 404 for an
// unknown owner or branch.
func TestLifeEventLists(t *testing.T) {
	ctx := context.Background()
	main := domain.MainBranchID
	events := memory.NewEventStore()
	read := memory.NewReadModelStore()
	server := api.NewServer(&config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text"},
		events, read, memory.NewSnapshotStore(events), nil, api.WithBranchStore(memory.NewBranchStore()))

	personID, familyID := uuid.New(), uuid.New()
	if err := read.SavePerson(ctx, main, &repository.PersonReadModel{ID: personID, GivenName: "Ada", Version: 1, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := read.SaveFamily(ctx, main, &repository.FamilyReadModel{ID: familyID, Version: 1, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := read.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: personID,
		FactType: domain.FactPersonDeath, DateRaw: "BEF 1900", Cause: "Fever", Age: "40y",
		ResearchStatus: domain.ResearchStatusProbable, Version: 3}); err != nil {
		t.Fatal(err)
	}
	if err := read.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "family", OwnerID: familyID,
		FactType: domain.FactFamilyMarriage, Address: &domain.Address{City: "Boston"}, HoldsRecordDetail: true, Version: 1}); err != nil {
		t.Fatal(err)
	}

	unknown := uuid.NewString()
	for _, tc := range []struct {
		name, path string
		status     int
		total      int
	}{
		{"person", "/api/v1/persons/" + personID.String() + "/life-events", http.StatusOK, 1},
		{"family", "/api/v1/families/" + familyID.String() + "/life-events", http.StatusOK, 1},
		{"unknown person", "/api/v1/persons/" + unknown + "/life-events", http.StatusNotFound, 0},
		{"unknown family", "/api/v1/families/" + unknown + "/life-events", http.StatusNotFound, 0},
		{"unknown branch", "/api/v1/persons/" + personID.String() + "/life-events?branch=" + unknown, http.StatusNotFound, 0},
		{"unknown family branch", "/api/v1/families/" + familyID.String() + "/life-events?branch=" + unknown, http.StatusNotFound, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := send(server, http.MethodGet, tc.path, "")
			if rec.Code != tc.status {
				t.Fatalf("GET %s = %d, want %d: %s", tc.path, rec.Code, tc.status, rec.Body)
			}
			if tc.status != http.StatusOK {
				return
			}
			var body api.LifeEventList
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Items == nil || len(body.Items) != tc.total || body.Total != tc.total {
				t.Fatalf("GET %s = %s, want %d items", tc.path, rec.Body, tc.total)
			}
		})
	}

	rec := send(server, http.MethodGet, "/api/v1/persons/"+personID.String()+"/life-events", "")
	var body api.LifeEventList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	e := body.Items[0]
	if e.Date == nil || e.Date.Year == nil || *e.Date.Year != 1900 || e.Date.Qualifier == nil || *e.Date.Qualifier != api.DateQualifierBef {
		t.Errorf("date = %+v, want BEF 1900", e.Date)
	}
	if e.Cause == nil || *e.Cause != "Fever" || e.Age == nil || *e.Age != "40y" {
		t.Errorf("cause/age = %v/%v", e.Cause, e.Age)
	}
	if e.ResearchStatus == nil || *e.ResearchStatus != api.ResearchStatusProbable || e.Version != 3 {
		t.Errorf("research_status/version = %v/%d", e.ResearchStatus, e.Version)
	}
	if e.OwnerType != "person" || e.Place != nil || e.PlaceResolved != nil || e.TypeDetail != nil {
		t.Errorf("owner_type/place/place_resolved/type_detail = %v/%v/%v/%v", e.OwnerType, e.Place, e.PlaceResolved, e.TypeDetail)
	}
	if e.Address != nil || e.HoldsRecordDetail != nil {
		t.Errorf("address/holds_record_detail = %v/%v, want both omitted", e.Address, e.HoldsRecordDetail)
	}

	// A family's record-detail row is marked and carries its address.
	rec = send(server, http.MethodGet, "/api/v1/families/"+familyID.String()+"/life-events", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	m := body.Items[0]
	if m.OwnerType != "family" || m.FactType != api.FactTypeFamilyMarriage || m.HoldsRecordDetail == nil || !*m.HoldsRecordDetail {
		t.Errorf("owner_type/fact_type/holds_record_detail = %v/%v/%v", m.OwnerType, m.FactType, m.HoldsRecordDetail)
	}
	if m.Address == nil || m.Address.City == nil || *m.Address.City != "Boston" {
		t.Errorf("address = %+v, want city Boston", m.Address)
	}
}
