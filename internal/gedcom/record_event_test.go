package gedcom_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// importLifeEvents imports data and returns its one person and the person's
// life events of factType.
func importLifeEvents(t *testing.T, data string, factType domain.FactType) (gedcom.PersonData, []gedcom.EventData) {
	t.Helper()
	_, persons, _, _, _, _, events, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(data))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(persons) != 1 {
		t.Fatalf("persons = %+v, want one", persons)
	}
	var matched []gedcom.EventData
	for _, e := range events {
		if e.FactType == factType {
			matched = append(matched, e)
		}
	}
	return persons[0], matched
}

// A later DEAT the record could hold does not replace the dated record death:
// the record keeps its date and descriptor, and the later one is a death life
// event, through a round trip with a stable export (#1766).
func TestRoundTrip_RecordDeathBesideLaterDeath(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n" +
		"1 DEAT Drowned\n2 DATE 1890\n2 CAUS Fever\n1 DEAT Shot\n0 TRLR\n"
	first := importAndExport(t, data)

	person, deaths := importLifeEvents(t, first, domain.FactPersonDeath)
	if person.DeathDate != "1890" {
		t.Fatalf("re-imported person = %+v, want death date 1890; export:\n%s", person, first)
	}
	// The two descriptors conflict, so the exporter writes one into the
	// record's DEAT and the other into a "1 DEAT Y", whichever event it
	// lists first: each ends up in the death notes or on a death event.
	kept := map[string]bool{person.DeathNotes: true}
	var cause bool
	for _, e := range deaths {
		kept[e.Notes], kept[e.Description] = true, true
		cause = cause || e.Cause == "Fever"
	}
	if !cause || !kept["Drowned"] || !kept["Shot"] {
		t.Errorf("re-imported death notes %q, death events %+v; want cause %q, %q and %q kept; export:\n%s",
			person.DeathNotes, deaths, "Fever", "Drowned", "Shot", first)
	}
	if second := importAndExport(t, first); second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// A later undated BIRT with only a descriptor or a note does not replace the
// dated record birth: it is a birth life event, which the exporter writes
// into the record's BIRT, so a re-import has it in the birth notes (#1766).
func TestRoundTrip_RecordBirthBesideLaterBirth(t *testing.T) {
	tests := []struct {
		name  string
		later string
		want  gedcom.EventData // the later birth's life event
		text  string
	}{
		{name: "descriptor", later: "1 BIRT Other\n", want: gedcom.EventData{Description: "Other"}, text: "Other"},
		{name: "note", later: "1 BIRT\n2 NOTE x\n", want: gedcom.EventData{Notes: "x"}, text: "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n1 BIRT\n2 DATE 1890\n" + tt.later + "0 TRLR\n"
			person, births := importLifeEvents(t, data, domain.FactPersonBirth)
			if person.BirthDate != "1890" || person.BirthNotes != "" {
				t.Fatalf("person = %+v, want birth date 1890 and no birth notes", person)
			}
			if len(births) != 1 || births[0].Description != tt.want.Description || births[0].Notes != tt.want.Notes || births[0].Date != "" {
				t.Fatalf("birth life events = %+v, want one with description %q and notes %q", births, tt.want.Description, tt.want.Notes)
			}

			first := importAndExport(t, data)
			person, births = importLifeEvents(t, first, domain.FactPersonBirth)
			if person.BirthDate != "1890" || person.BirthNotes != tt.text || len(births) != 0 {
				t.Fatalf("re-imported person = %+v, births %+v, want birth date 1890, birth notes %q and no birth life event; export:\n%s",
					person, births, tt.text, first)
			}
			if second := importAndExport(t, first); second != first {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// The record holds the first BIRT or DEAT with a date or a place, whatever
// comes before it, and each other one the record could hold is a life event
// with its date, place, notes and cause (#1766, #1777).
func TestImport_RecordEventIsFirstDated(t *testing.T) {
	tests := []struct {
		name      string
		events    string
		factType  domain.FactType
		wantDate  string // the record's
		wantNotes string // the record's
		want      gedcom.EventData
	}{
		{name: "undated birth first", events: "1 BIRT\n2 NOTE x\n1 BIRT\n2 DATE 1890\n", factType: domain.FactPersonBirth,
			wantDate: "1890", want: gedcom.EventData{Notes: "x"}},
		{name: "two dated births", events: "1 BIRT\n2 DATE 1890\n2 NOTE a\n1 BIRT\n2 DATE 1891\n2 PLAC Springfield\n2 NOTE b\n",
			factType: domain.FactPersonBirth, wantDate: "1890", wantNotes: "a", want: gedcom.EventData{Date: "1891", Place: "Springfield", Notes: "b"}},
		{name: "undated death first", events: "1 DEAT Y\n2 NOTE x\n1 DEAT\n2 DATE 1890\n", factType: domain.FactPersonDeath,
			wantDate: "1890", want: gedcom.EventData{Notes: "x"}},
		{name: "placed birth first", events: "1 BIRT\n2 PLAC Boston\n1 BIRT\n2 DATE 1890\n", factType: domain.FactPersonBirth,
			wantDate: "", want: gedcom.EventData{Date: "1890"}},
		{name: "dated birth before placed birth", events: "1 BIRT\n2 DATE 1890\n1 BIRT\n2 PLAC Boston\n", factType: domain.FactPersonBirth,
			wantDate: "1890", want: gedcom.EventData{Place: "Boston"}},
		{name: "two dated deaths", events: "1 DEAT\n2 DATE 1890\n1 DEAT\n2 DATE 1891\n2 CAUS Fever\n", factType: domain.FactPersonDeath,
			wantDate: "1890", want: gedcom.EventData{Date: "1891", Cause: "Fever"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n" + tt.events + "0 TRLR\n"
			person, events := importLifeEvents(t, data, tt.factType)
			date, notes := person.BirthDate, person.BirthNotes
			if tt.factType == domain.FactPersonDeath {
				date, notes = person.DeathDate, person.DeathNotes
			}
			if date != tt.wantDate || notes != tt.wantNotes {
				t.Errorf("record date %q, notes %q; want %q, %q", date, notes, tt.wantDate, tt.wantNotes)
			}
			if len(events) != 1 {
				t.Fatalf("life events = %+v, want one", events)
			}
			e := events[0]
			if e.Date != tt.want.Date || e.Place != tt.want.Place || e.Notes != tt.want.Notes || e.Cause != tt.want.Cause {
				t.Errorf("life event = %+v, want date %q, place %q, notes %q, cause %q", e, tt.want.Date, tt.want.Place, tt.want.Notes, tt.want.Cause)
			}
			if second, first := importAndExport(t, importAndExport(t, data)), importAndExport(t, data); second != first {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// A dateless birth life event beside a dated record birth that the exporter
// writes as a BIRT of its own, such as one with a TYPE, an age, a cause or an
// address, round-trips with the record's date and the event's detail kept
// (#1766).
func TestRoundTrip_BirthEventBesideRecordBirth(t *testing.T) {
	tests := []struct {
		name  string
		event repository.EventReadModel
		check func(e gedcom.EventData) bool
	}{
		{name: "type", event: repository.EventReadModel{TypeDetail: "Stillborn"}, check: func(e gedcom.EventData) bool { return e.TypeDetail == "Stillborn" }},
		{name: "age", event: repository.EventReadModel{Age: "0"}, check: func(e gedcom.EventData) bool { return e.Age == "0" }},
		{name: "cause", event: repository.EventReadModel{Cause: "Breech"}, check: func(e gedcom.EventData) bool { return e.Cause == "Breech" }},
		{name: "address", event: repository.EventReadModel{Address: &domain.Address{Line1: "1 Main St"}},
			check: func(e gedcom.EventData) bool { return e.Address != nil && e.Address.Line1 == "1 Main St" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			rs := memory.NewReadModelStore()
			person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "A", Surname: "B", BirthDateRaw: "1850", Version: 1}
			if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
				t.Fatalf("SavePerson: %v", err)
			}
			event := tt.event
			event.ID, event.OwnerType, event.OwnerID, event.FactType = uuid.New(), "person", person.ID, domain.FactPersonBirth
			if err := rs.SaveEvent(ctx, domain.MainBranchID, &event); err != nil {
				t.Fatalf("SaveEvent: %v", err)
			}
			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
				t.Fatalf("Export: %v", err)
			}
			first := buf.String()

			imported, births := importLifeEvents(t, first, domain.FactPersonBirth)
			if imported.BirthDate != "1850" {
				t.Errorf("re-imported birth date = %q, want 1850; export:\n%s", imported.BirthDate, first)
			}
			if len(births) != 1 || !tt.check(births[0]) {
				t.Errorf("re-imported birth life events = %+v, want one with the event's detail; export:\n%s", births, first)
			}
			if second := importAndExport(t, first); second != first {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// The cause of the record's DEAT stays on its merged death event beside a
// later dated DEAT, which is a death life event of its own (#1766).
func TestImport_RecordDeathCauseBesideLaterDatedDeath(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n" +
		"1 DEAT\n2 DATE 1890\n2 CAUS Fever\n1 DEAT\n2 DATE 1891\n0 TRLR\n"
	person, deaths := importLifeEvents(t, data, domain.FactPersonDeath)
	if person.DeathDate != "1890" {
		t.Errorf("record death date = %q, want 1890", person.DeathDate)
	}
	if len(deaths) != 2 || deaths[0].Date != "" || deaths[0].Cause != "Fever" || deaths[1].Date != "1891" || deaths[1].Cause != "" {
		t.Fatalf("death life events = %+v, want a dateless one with cause Fever, then one dated 1891", deaths)
	}
	first := importAndExport(t, data)
	if second := importAndExport(t, first); second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// An undated record birth or death with a place keeps its role beside a dated
// life event of the same kind: the exporter writes the record's BIRT or DEAT
// first, and the importer takes it as the record because it has a place, so
// the dated one stays a life event with its date and place (#1777). A place
// with only coordinates counts, as the exporter writes it under a valueless
// PLAC (#1807).
func TestRoundTrip_UndatedRecordEventBesideDatedLifeEvent(t *testing.T) {
	lat, long := "N42.36", "W71.06"
	place := func(name string, lat *string) string {
		if lat != nil {
			return name + "@" + *lat
		}
		return name
	}
	tests := []struct {
		name      string
		factType  domain.FactType
		record    func(p *repository.PersonReadModel)
		got       func(p gedcom.PersonData) (date, place string)
		wantPlace string
	}{
		{name: "birth", factType: domain.FactPersonBirth,
			record:    func(p *repository.PersonReadModel) { p.BirthPlace = "Boston" },
			got:       func(p gedcom.PersonData) (string, string) { return p.BirthDate, place(p.BirthPlace, p.BirthPlaceLat) },
			wantPlace: "Boston"},
		{name: "death", factType: domain.FactPersonDeath,
			record:    func(p *repository.PersonReadModel) { p.DeathPlace = "Boston" },
			got:       func(p gedcom.PersonData) (string, string) { return p.DeathDate, place(p.DeathPlace, p.DeathPlaceLat) },
			wantPlace: "Boston"},
		{name: "birth with only coordinates", factType: domain.FactPersonBirth,
			record:    func(p *repository.PersonReadModel) { p.BirthPlaceLat, p.BirthPlaceLong = &lat, &long },
			got:       func(p gedcom.PersonData) (string, string) { return p.BirthDate, place(p.BirthPlace, p.BirthPlaceLat) },
			wantPlace: "@" + lat},
		{name: "death with only coordinates", factType: domain.FactPersonDeath,
			record:    func(p *repository.PersonReadModel) { p.DeathPlaceLat, p.DeathPlaceLong = &lat, &long },
			got:       func(p gedcom.PersonData) (string, string) { return p.DeathDate, place(p.DeathPlace, p.DeathPlaceLat) },
			wantPlace: "@" + lat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			rs := memory.NewReadModelStore()
			person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "A", Surname: "B", Version: 1}
			tt.record(person)
			if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
				t.Fatalf("SavePerson: %v", err)
			}
			event := &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: person.ID,
				FactType: tt.factType, DateRaw: "1890", Place: "Salem"}
			if err := rs.SaveEvent(ctx, domain.MainBranchID, event); err != nil {
				t.Fatalf("SaveEvent: %v", err)
			}
			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
				t.Fatalf("Export: %v", err)
			}
			first := buf.String()

			imported, events := importLifeEvents(t, first, tt.factType)
			if date, place := tt.got(imported); date != "" || place != tt.wantPlace {
				t.Errorf("re-imported record date %q, place %q; want no date and %q; export:\n%s", date, place, tt.wantPlace, first)
			}
			if len(events) != 1 || events[0].Date != "1890" || events[0].Place != "Salem" {
				t.Errorf("re-imported life events = %+v, want one dated 1890 in Salem; export:\n%s", events, first)
			}
			if second := importAndExport(t, first); second != first {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// A placed record BIRT keeps its age, cause and address beside a later dated
// BIRT: the record holds the place, a birth life event marked as holding the
// record's detail holds the rest, and the dated BIRT is a life event; the
// exporter writes the detail back into the record's BIRT, so a round trip
// keeps each and the export is stable (#1777). A record BIRT with no such
// detail gets no extra life event.
func TestRoundTrip_RecordBirthKeepsItsDetail(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n" +
		"1 BIRT\n2 PLAC Boston\n2 AGE 0y\n2 CAUS Breech\n2 ADDR 1 Main St\n1 BIRT\n2 DATE 1800\n0 TRLR\n"
	check := func(stage, data string) {
		t.Helper()
		person, births := importLifeEvents(t, data, domain.FactPersonBirth)
		if person.BirthPlace != "Boston" || person.BirthDate != "" {
			t.Errorf("%s: record birth = %q, %q; want Boston, undated", stage, person.BirthDate, person.BirthPlace)
		}
		var detail, dated int
		for _, e := range births {
			switch {
			case e.HoldsRecordDetail && e.Age == "0y" && e.Cause == "Breech" && e.Address != nil &&
				e.Address.Line1 == "1 Main St" && e.Date == "" && e.Place == "":
				detail++
			case !e.HoldsRecordDetail && e.Date == "1800" && e.Age == "" && e.Cause == "" && e.Address == nil:
				dated++
			}
		}
		if len(births) != 2 || detail != 1 || dated != 1 {
			t.Errorf("%s: birth events = %+v; want the record's detail and the 1800 birth", stage, births)
		}
	}
	check("import", data)
	first := importAndExport(t, data)
	if !strings.Contains(first, "1 BIRT\n2 PLAC Boston\n2 CAUS Breech\n2 AGE 0y\n2 ADDR 1 Main St\n1 BIRT\n2 DATE 1800\n") {
		t.Errorf("export does not write the detail into the record's BIRT:\n%s", first)
	}
	check("re-import", first)
	if second := importAndExport(t, first); second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}

	_, births := importLifeEvents(t, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n"+
		"1 BIRT\n2 PLAC Boston\n1 BIRT\n2 DATE 1800\n0 TRLR\n", domain.FactPersonBirth)
	if len(births) != 1 || births[0].HoldsRecordDetail {
		t.Errorf("birth events without detail = %+v, want only the 1800 birth", births)
	}
}

// A record BIRT holding only an age, cause or address, with no date, place,
// notes or TYPE, is written as the record's BIRT, not as a "1 BIRT Y" that
// re-import would read as a bare birth: a dateless BIRT with a note after it
// would then become the record's birth and the detail a birth of its own.
// Its note is written into the record's BIRT (#1714), and the export is
// stable.
func TestRoundTrip_DetailOnlyRecordBirthKeepsItsRole(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n" +
		"1 BIRT\n2 AGE 0y\n2 ADDR 1 Main St\n1 BIRT\n2 NOTE Family bible\n0 TRLR\n"
	_, births := importLifeEvents(t, data, domain.FactPersonBirth)
	if len(births) != 2 {
		t.Fatalf("import: birth events = %+v; want the record's detail and the noted birth", births)
	}
	first := importAndExport(t, data)
	if !strings.Contains(first, "1 BIRT\n2 AGE 0y\n2 ADDR 1 Main St\n2 NOTE Family bible\n") || strings.Contains(first, "BIRT Y") {
		t.Errorf("export does not write the detail as the record's BIRT:\n%s", first)
	}
	person, births := importLifeEvents(t, first, domain.FactPersonBirth)
	if person.BirthNotes != "Family bible" || len(births) != 1 || !births[0].HoldsRecordDetail ||
		births[0].Age != "0y" || births[0].Address == nil || births[0].Address.Line1 != "1 Main St" {
		t.Errorf("re-import: record birth notes %q, birth events %+v; want the note on the record and its detail marked",
			person.BirthNotes, births)
	}
	if second := importAndExport(t, first); second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}
