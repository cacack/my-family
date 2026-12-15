package command_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// lifeEventFixture is a handler with one person and one family to own life
// events (#1360).
type lifeEventFixture struct {
	ctx      context.Context
	events   *memory.EventStore
	read     *memory.ReadModelStore
	handler  *command.Handler
	personID uuid.UUID
	familyID uuid.UUID
}

func newLifeEventFixture(t *testing.T) *lifeEventFixture {
	t.Helper()
	f := &lifeEventFixture{ctx: context.Background(), events: memory.NewEventStore(), read: memory.NewReadModelStore()}
	f.handler = command.NewHandler(f.events, f.read)
	p1, err := f.handler.CreatePerson(f.ctx, command.CreatePersonInput{GivenName: "John", Surname: "Doe"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := f.handler.CreatePerson(f.ctx, command.CreatePersonInput{GivenName: "Jane", Surname: "Doe"})
	if err != nil {
		t.Fatal(err)
	}
	fam, err := f.handler.CreateFamily(f.ctx, command.CreateFamilyInput{Partner1ID: &p1.ID, Partner2ID: &p2.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.personID, f.familyID = p1.ID, fam.ID
	return f
}

// create creates a life event, owned by the person unless input names an
// owner, failing the test on error.
func (f *lifeEventFixture) create(t *testing.T, input command.CreateLifeEventInput) *command.CreateLifeEventResult {
	t.Helper()
	if input.PersonID == nil && input.FamilyID == nil {
		input.PersonID = &f.personID
	}
	result, err := f.handler.CreateLifeEvent(f.ctx, input)
	if err != nil {
		t.Fatalf("CreateLifeEvent: %v", err)
	}
	return result
}

// lastEvent returns the last event logged on the life event's stream.
func (f *lifeEventFixture) lastEvent(t *testing.T, id uuid.UUID) domain.Event {
	t.Helper()
	stored, err := f.events.ReadStream(f.ctx, id)
	if err != nil || len(stored) == 0 {
		t.Fatalf("ReadStream(%s) = %d events, %v", id, len(stored), err)
	}
	event, err := stored[len(stored)-1].DecodeEvent()
	if err != nil {
		t.Fatal(err)
	}
	return event
}

func (f *lifeEventFixture) stored(t *testing.T, id uuid.UUID) *repository.EventReadModel {
	t.Helper()
	e, err := f.read.GetEvent(f.ctx, domain.MainBranchID, id)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestCreateLifeEvent_Owners(t *testing.T) {
	f := newLifeEventFixture(t)

	person := f.create(t, command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonGenericEvent,
		TypeDetail: "Migration", Date: "about 1850", Place: "Boston", PlaceLatitude: ptr(" n42.3601 "), PlaceLongitude: ptr("W71.0589"),
		Description: "Moved west", Cause: "Gold", Age: "30y", Notes: "From a letter"})
	created, ok := f.lastEvent(t, person.ID).(domain.LifeEventCreated)
	if !ok {
		t.Fatalf("logged %T, want LifeEventCreated", f.lastEvent(t, person.ID))
	}
	if created.PersonID == nil || *created.PersonID != f.personID || created.FamilyID != nil {
		t.Errorf("owner = %v/%v, want person %s", created.PersonID, created.FamilyID, f.personID)
	}
	if created.Date == nil || created.Date.Raw != "ABT 1850" {
		t.Errorf("date = %v, want ABT 1850", created.Date)
	}
	if created.TypeDetail != "Migration" || created.Notes != "From a letter" || *created.PlaceLat != "N42.3601" || *created.PlaceLong != "W71.0589" {
		t.Errorf("created = %+v", created)
	}
	e := f.stored(t, person.ID)
	if e == nil || e.OwnerType != "person" || e.DateRaw != "ABT 1850" || e.TypeDetail != "Migration" || e.Notes != "From a letter" ||
		e.Place != "Boston" || e.Description != "Moved west" || e.Cause != "Gold" || e.Age != "30y" || e.Version != person.Version {
		t.Errorf("read model = %+v", e)
	}

	family := f.create(t, command.CreateLifeEventInput{FamilyID: &f.familyID, FactType: domain.FactFamilyEngagement, Date: "1880"})
	created = f.lastEvent(t, family.ID).(domain.LifeEventCreated)
	if created.FamilyID == nil || *created.FamilyID != f.familyID || created.PersonID != nil {
		t.Errorf("owner = %v/%v, want family %s", created.PersonID, created.FamilyID, f.familyID)
	}
	if e := f.stored(t, family.ID); e == nil || e.OwnerType != "family" || e.OwnerID != f.familyID {
		t.Errorf("family read model = %+v", e)
	}
}

func TestCreateLifeEvent_Rejected(t *testing.T) {
	f := newLifeEventFixture(t)
	unknown := uuid.New()
	tests := []struct {
		name  string
		input command.CreateLifeEventInput
		want  error
	}{
		{"neither owner", command.CreateLifeEventInput{FactType: domain.FactPersonBurial}, command.ErrInvalidInput},
		{"both owners", command.CreateLifeEventInput{PersonID: &f.personID, FamilyID: &f.familyID, FactType: domain.FactPersonBurial}, command.ErrInvalidInput},
		{"unknown person", command.CreateLifeEventInput{PersonID: &unknown, FactType: domain.FactPersonBurial}, command.ErrPersonNotFound},
		{"unknown family", command.CreateLifeEventInput{FamilyID: &unknown, FactType: domain.FactFamilyEngagement}, command.ErrFamilyNotFound},
		{"person record fact", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonBirth}, command.ErrInvalidInput},
		{"family record fact", command.CreateLifeEventInput{FamilyID: &f.familyID, FactType: domain.FactFamilyMarriage}, command.ErrInvalidInput},
		{"family type on a person", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactFamilyEngagement}, command.ErrInvalidInput},
		{"person type on a family", command.CreateLifeEventInput{FamilyID: &f.familyID, FactType: domain.FactPersonBurial}, command.ErrInvalidInput},
		{"attribute type", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonOccupation}, command.ErrInvalidInput},
		{"impossible date", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonBurial, Date: "31 FEB 1900"}, command.ErrInvalidInput},
		{"one coordinate", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonBurial, Place: "Boston", PlaceLatitude: ptr("N42")}, command.ErrInvalidInput},
		{"coordinates without a place", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonBurial, PlaceLatitude: ptr("N42"), PlaceLongitude: ptr("W71")}, command.ErrInvalidInput},
		{"long place", command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonBurial, Place: string(make([]byte, 501))}, command.ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := f.handler.CreateLifeEvent(f.ctx, tt.input); !errors.Is(err, tt.want) {
				t.Errorf("CreateLifeEvent = %v, want %v", err, tt.want)
			}
		})
	}

	var dateErr *command.InvalidDateError
	_, err := f.handler.CreateLifeEvent(f.ctx, command.CreateLifeEventInput{PersonID: &f.personID, FactType: domain.FactPersonBurial, Date: "31 FEB 1900"})
	if !errors.As(err, &dateErr) || dateErr.Field != "date" {
		t.Errorf("impossible date error = %v, want an InvalidDateError on date", err)
	}
}

func TestUpdateLifeEvent(t *testing.T) {
	f := newLifeEventFixture(t)
	setup := func(t *testing.T) *command.CreateLifeEventResult {
		return f.create(t, command.CreateLifeEventInput{FactType: domain.FactPersonResidence, TypeDetail: "Lodger", Date: "1900",
			Place: "Cambridge", PlaceLatitude: ptr("N42.3736"), PlaceLongitude: ptr("W71.1097"), Description: "With an aunt", Notes: "Census"})
	}

	t.Run("records only the changed fields", func(t *testing.T) {
		le := setup(t)
		result, err := f.handler.UpdateLifeEvent(f.ctx, command.UpdateLifeEventInput{ID: le.ID, Version: le.Version,
			TypeDetail: command.Set("Boarder"), Date: command.Set("about 1901"), Place: command.Set("Cambridge"),
			PlaceLatitude: command.Set("N42.5"), PlaceLongitude: command.Set("W71.2"), Description: command.Set("With an aunt"),
			Notes: command.Clear[string](), Age: command.Set("20")})
		if err != nil {
			t.Fatalf("UpdateLifeEvent: %v", err)
		}
		updated, ok := f.lastEvent(t, le.ID).(domain.LifeEventUpdated)
		if !ok {
			t.Fatalf("logged %T, want LifeEventUpdated", f.lastEvent(t, le.ID))
		}
		keys := slices.Sorted(maps.Keys(updated.Changes))
		if want := []string{"age", "date", "notes", "place_lat", "place_long", "type_detail"}; !slices.Equal(keys, want) {
			t.Errorf("change keys = %v, want %v", keys, want)
		}
		if updated.Changes["date"] != "ABT 1901" {
			t.Errorf("date change = %v, want ABT 1901", updated.Changes["date"])
		}
		e := f.stored(t, le.ID)
		if e.TypeDetail != "Boarder" || e.Notes != "" || *e.PlaceLat != "N42.5" || *e.PlaceLong != "W71.2" || e.DateRaw != "ABT 1901" ||
			e.Age != "20" || e.Version != result.Version {
			t.Errorf("read model = %+v", e)
		}
	})

	t.Run("no change logs nothing", func(t *testing.T) {
		le := setup(t)
		result, err := f.handler.UpdateLifeEvent(f.ctx, command.UpdateLifeEventInput{ID: le.ID, Version: le.Version,
			Place: command.Set("Cambridge"), Date: command.Set("1900")})
		if err != nil || result.Version != le.Version {
			t.Errorf("UpdateLifeEvent = %v, %v; want version %d", result, err, le.Version)
		}
	})

	t.Run("clearing the place clears its pair", func(t *testing.T) {
		le := setup(t)
		if _, err := f.handler.UpdateLifeEvent(f.ctx, command.UpdateLifeEventInput{ID: le.ID, Version: le.Version, Place: command.Clear[string]()}); err != nil {
			t.Fatal(err)
		}
		if e := f.stored(t, le.ID); e.Place != "" || e.PlaceLat != nil || e.PlaceLong != nil {
			t.Errorf("read model = %+v, want place and pair cleared", e)
		}
	})

	t.Run("refused", func(t *testing.T) {
		le := setup(t)
		negated := domain.NewLifeEvent(f.personID, domain.FactPersonBirth)
		negated.IsNegated = true
		if err := repository.NewProjector(f.read, nil).Project(f.ctx, domain.NewLifeEventCreatedFromModel(negated), 1, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
		tests := []struct {
			name  string
			input command.UpdateLifeEventInput
			want  error
		}{
			{"stale version", command.UpdateLifeEventInput{ID: le.ID, Version: le.Version + 1, Age: command.Set("1")}, repository.ErrConcurrencyConflict},
			{"unknown", command.UpdateLifeEventInput{ID: uuid.New(), Version: 1}, command.ErrLifeEventNotFound},
			{"record fact row", command.UpdateLifeEventInput{ID: negated.ID, Version: 1, Age: command.Set("1")}, command.ErrInvalidInput},
			{"impossible date", command.UpdateLifeEventInput{ID: le.ID, Version: le.Version, Date: command.Set("31 FEB 1900")}, command.ErrInvalidInput},
			{"one coordinate", command.UpdateLifeEventInput{ID: le.ID, Version: le.Version, PlaceLatitude: command.Set("N1")}, command.ErrInvalidInput},
			{"long description", command.UpdateLifeEventInput{ID: le.ID, Version: le.Version, Description: command.Set(string(make([]byte, 2001)))}, command.ErrInvalidInput},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if _, err := f.handler.UpdateLifeEvent(f.ctx, tt.input); !errors.Is(err, tt.want) {
					t.Errorf("UpdateLifeEvent = %v, want %v", err, tt.want)
				}
			})
		}
	})
}

func TestDeleteLifeEvent(t *testing.T) {
	f := newLifeEventFixture(t)
	source, err := f.handler.CreateSource(f.ctx, command.CreateSourceInput{SourceType: "book", Title: "Register"})
	if err != nil {
		t.Fatal(err)
	}
	cite := func(t *testing.T, factID *uuid.UUID) uuid.UUID {
		t.Helper()
		citation, err := f.handler.CreateCitation(f.ctx, command.CreateCitationInput{SourceID: source.ID,
			FactType: string(domain.FactPersonBurial), FactOwnerID: f.personID, FactID: factID})
		if err != nil {
			t.Fatal(err)
		}
		return citation.ID
	}

	t.Run("emits LifeEventDeleted despite a whole-fact citation", func(t *testing.T) {
		cite(t, nil)
		le := f.create(t, command.CreateLifeEventInput{FactType: domain.FactPersonBurial})
		if err := f.handler.DeleteLifeEvent(f.ctx, le.ID, le.Version, "mistake"); err != nil {
			t.Fatalf("DeleteLifeEvent: %v", err)
		}
		if deleted, ok := f.lastEvent(t, le.ID).(domain.LifeEventDeleted); !ok || deleted.Reason != "mistake" {
			t.Errorf("logged %+v, want LifeEventDeleted", f.lastEvent(t, le.ID))
		}
		if e := f.stored(t, le.ID); e != nil {
			t.Errorf("read model still has %+v", e)
		}
	})

	t.Run("refused when a citation names the event", func(t *testing.T) {
		le := f.create(t, command.CreateLifeEventInput{FactType: domain.FactPersonBurial})
		citationID := cite(t, &le.ID)
		err := f.handler.DeleteLifeEvent(f.ctx, le.ID, le.Version, "")
		if !errors.Is(err, command.ErrLifeEventHasCitations) {
			t.Errorf("DeleteLifeEvent = %v, want ErrLifeEventHasCitations", err)
		}
		// The refusal names the blocking citation and its source (#1949).
		var cited *command.LifeEventCitedError
		if !errors.As(err, &cited) {
			t.Fatalf("DeleteLifeEvent = %v, want a LifeEventCitedError", err)
		}
		want := command.LifeEventCitedError{CitationID: citationID, SourceID: source.ID, SourceTitle: "Register"}
		if *cited != want {
			t.Errorf("LifeEventCitedError = %+v, want %+v", *cited, want)
		}
	})

	t.Run("refused when evidence names the event", func(t *testing.T) {
		burial := string(domain.FactPersonBurial)
		tests := []struct {
			name   string
			record func(factID uuid.UUID) error
		}{
			{"analysis", func(factID uuid.UUID) error {
				_, err := f.handler.CreateEvidenceAnalysis(f.ctx, command.CreateEvidenceAnalysisInput{
					FactType: burial, SubjectID: f.personID, FactID: &factID, Conclusion: "Buried 1880"})
				return err
			}},
			{"proof summary", func(factID uuid.UUID) error {
				_, err := f.handler.CreateProofSummary(f.ctx, command.CreateProofSummaryInput{
					FactType: burial, SubjectID: f.personID, FactID: &factID, Conclusion: "Buried 1880", Argument: "The register says so"})
				return err
			}},
			// A conflict outlives the analysis that named the event, so only
			// the conflict check sees it (#1954).
			{"conflict", func(factID uuid.UUID) error {
				if _, err := f.handler.CreateEvidenceAnalysis(f.ctx, command.CreateEvidenceAnalysisInput{
					FactType: burial, SubjectID: f.personID, Conclusion: "Buried 1880"}); err != nil {
					return err
				}
				named, err := f.handler.CreateEvidenceAnalysis(f.ctx, command.CreateEvidenceAnalysisInput{
					FactType: burial, SubjectID: f.personID, FactID: &factID, Conclusion: "Buried 1881"})
				if err != nil {
					return err
				}
				if named.ConflictID == nil {
					return errors.New("no conflict detected")
				}
				if err := f.handler.DeleteEvidenceAnalysis(f.ctx, named.ID, named.Version, ""); err != nil {
					return err
				}
				conflict, err := f.read.GetEvidenceConflict(f.ctx, domain.MainBranchID, *named.ConflictID)
				if err != nil || conflict == nil || conflict.FactID == nil || *conflict.FactID != factID {
					return fmt.Errorf("conflict = %+v, %v; want one naming the event", conflict, err)
				}
				return nil
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				le := f.create(t, command.CreateLifeEventInput{FactType: domain.FactPersonBurial})
				if err := tt.record(le.ID); err != nil {
					t.Fatal(err)
				}
				if err := f.handler.DeleteLifeEvent(f.ctx, le.ID, le.Version, ""); !errors.Is(err, command.ErrLifeEventHasEvidence) {
					t.Errorf("DeleteLifeEvent = %v, want ErrLifeEventHasEvidence", err)
				}
			})
		}
	})

	t.Run("stale version and unknown", func(t *testing.T) {
		le := f.create(t, command.CreateLifeEventInput{FactType: domain.FactPersonBurial})
		if err := f.handler.DeleteLifeEvent(f.ctx, le.ID, le.Version+1, ""); !errors.Is(err, repository.ErrConcurrencyConflict) {
			t.Errorf("stale DeleteLifeEvent = %v", err)
		}
		if err := f.handler.DeleteLifeEvent(f.ctx, uuid.New(), 1, ""); !errors.Is(err, command.ErrLifeEventNotFound) {
			t.Errorf("unknown DeleteLifeEvent = %v", err)
		}
	})
}

// An imported negative assertion or competing death can be deleted as a life
// event; the row holding the record's own detail cannot (#1951).
func TestDeleteLifeEvent_RecordFactRows(t *testing.T) {
	f := newLifeEventFixture(t)
	const ged = "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Negated/\n1 NO BIRT\n" +
		"1 DEAT\n2 DATE 1890\n2 CAUS Fever\n1 DEAT\n2 DATE 1891\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE 1880\n2 AGE 25y\n1 NO MARR\n0 TRLR\n"
	if _, err := f.handler.ImportGedcom(f.ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	events, err := repository.ListAll(f.ctx, 100, f.read.ListEvents)
	if err != nil {
		t.Fatal(err)
	}
	var negated, competing, detail, negatedMarriage, marriageDetail *repository.EventReadModel
	for i, e := range events {
		switch {
		case e.FactType == domain.FactFamilyMarriage && e.IsNegated:
			negatedMarriage = &events[i]
		case e.FactType == domain.FactFamilyMarriage && e.HoldsRecordDetail:
			marriageDetail = &events[i]
		case e.IsNegated:
			negated = &events[i]
		case e.HoldsRecordDetail:
			detail = &events[i]
		case e.FactType == domain.FactPersonDeath:
			competing = &events[i]
		}
	}
	if negated == nil || competing == nil || detail == nil || negatedMarriage == nil || marriageDetail == nil {
		t.Fatalf("imported rows: negated %v, competing %v, detail %v, negated marriage %v, marriage detail %v",
			negated, competing, detail, negatedMarriage, marriageDetail)
	}

	tests := []struct {
		name string
		row  *repository.EventReadModel
		want error
	}{
		{"record detail row refused", detail, command.ErrInvalidInput},
		{"marriage record detail row refused", marriageDetail, command.ErrInvalidInput},
		{"negative assertion deleted", negated, nil},
		{"competing death deleted", competing, nil},
		{"negated marriage deleted", negatedMarriage, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := f.handler.DeleteLifeEvent(f.ctx, tt.row.ID, tt.row.Version, ""); !errors.Is(err, tt.want) {
				t.Fatalf("DeleteLifeEvent = %v, want %v", err, tt.want)
			}
			if gone := f.stored(t, tt.row.ID) == nil; gone != (tt.want == nil) {
				t.Errorf("row deleted = %v, want %v", gone, tt.want == nil)
			}
		})
	}
}

// A PUT on a birth, death or marriage row says why it is refused: the row
// holding the record's detail is changed on the record, any other can only be
// deleted.
func TestUpdateLifeEvent_RecordFactRowMessages(t *testing.T) {
	f := newLifeEventFixture(t)
	const ged = "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Negated/\n1 NO BIRT\n" +
		"1 DEAT\n2 DATE 1890\n2 CAUS Fever\n0 TRLR\n"
	if _, err := f.handler.ImportGedcom(f.ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	events, err := repository.ListAll(f.ctx, 100, f.read.ListEvents)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		want := "cannot be edited as a life event, only deleted"
		if e.HoldsRecordDetail {
			want = "record detail is changed on that record"
		}
		_, err := f.handler.UpdateLifeEvent(f.ctx, command.UpdateLifeEventInput{ID: e.ID, Version: e.Version, Age: command.Set("1")})
		if !errors.Is(err, command.ErrInvalidInput) || !strings.Contains(err.Error(), want) {
			t.Errorf("UpdateLifeEvent(%s, detail %v) = %v, want ErrInvalidInput saying %q", e.FactType, e.HoldsRecordDetail, err, want)
		}
	}
}

// A citation from a source with no title is named by its ID alone.
func TestLifeEventCitedError_NoTitle(t *testing.T) {
	id := uuid.New()
	err := &command.LifeEventCitedError{CitationID: id}
	if got, want := err.Error(), fmt.Sprintf("%v: cited (citation %s)", command.ErrLifeEventHasCitations, id); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// A log replayed from a v0.16 to v0.19 import holds the merged death row
// with the record DEAT's cause but no holds_record_detail mark; it is refused
// as the record detail row, while the competing bare death the same import
// kept apart can still be deleted (#2063).
func TestDeleteLifeEvent_LegacyDeathDetail(t *testing.T) {
	f := newLifeEventFixture(t)
	person, err := f.handler.CreatePerson(f.ctx, command.CreatePersonInput{GivenName: "Old", Surname: "Import", DeathDate: "1890"})
	if err != nil {
		t.Fatal(err)
	}
	replay := func(cause string, at time.Time) uuid.UUID {
		le := domain.NewLifeEvent(person.ID, domain.FactPersonDeath)
		le.Cause = cause
		created := domain.NewLifeEventCreatedFromModel(le)
		created.Timestamp = at
		if err := f.events.Append(f.ctx, le.ID, "event", []domain.Event{created}, -1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
		if err := repository.NewProjector(f.read, nil).Project(f.ctx, created, 1, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
		return le.ID
	}
	imported := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	competing := replay("Drowning", imported.Add(time.Millisecond))
	merged := replay("Fever", imported)

	err = f.handler.DeleteLifeEvent(f.ctx, merged, 1, "")
	if !errors.Is(err, command.ErrInvalidInput) || !strings.Contains(err.Error(), "record detail") {
		t.Errorf("DeleteLifeEvent(merged) = %v, want the record detail refusal", err)
	}
	if f.stored(t, merged) == nil {
		t.Error("merged row deleted")
	}
	if _, err := f.handler.UpdateLifeEvent(f.ctx, command.UpdateLifeEventInput{ID: merged, Version: 1, Age: command.Set("1")}); err == nil ||
		!strings.Contains(err.Error(), "record detail") {
		t.Errorf("UpdateLifeEvent(merged) = %v, want the record detail refusal", err)
	}
	if err := f.handler.DeleteLifeEvent(f.ctx, competing, 1, ""); err != nil {
		t.Fatalf("DeleteLifeEvent(competing) = %v", err)
	}
	if f.stored(t, competing) != nil {
		t.Error("competing row kept")
	}
}

// A dated DEAT beside "1 DEAT Drowned" with a CAUS imports as the record's
// death and a competing death with a descriptor and a cause, which no import
// marks (the merged row has nothing to hold, so it is dropped). That row is
// not taken for an older import's unmarked record detail row: it can be
// deleted (#2063).
func TestDeleteLifeEvent_DescriptorDeathIsNotRecordDetail(t *testing.T) {
	f := newLifeEventFixture(t)
	const ged = "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Drowned/\n" +
		"1 DEAT\n2 DATE 1890\n1 DEAT Drowned\n2 CAUS Drowning\n0 TRLR\n"
	if _, err := f.handler.ImportGedcom(f.ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	events, err := repository.ListAll(f.ctx, 100, f.read.ListEvents)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Description != "Drowned" || events[0].Cause != "Drowning" || events[0].HoldsRecordDetail {
		t.Fatalf("events = %+v, want one unmarked death described Drowned with its cause", events)
	}
	if err := f.handler.DeleteLifeEvent(f.ctx, events[0].ID, events[0].Version, ""); err != nil {
		t.Fatalf("DeleteLifeEvent = %v, want the competing death deleted", err)
	}
	if f.stored(t, events[0].ID) != nil {
		t.Error("competing death kept")
	}
}
