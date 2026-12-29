package gedcom_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Where a media link lands on export after merges and privacy filtering
// (#1899). Birth citations with no fact_id beside a BIRT only media writes are
// checked by TestRoundTrip_UnlinkedBirthCitationBesideMediaOnlyRecordBirth,
// and families whose partners merge by TestMergePersons_KeepsMarriageMedia.

// exportMediaStore exports rs as GEDCOM 7.0 through reads, which is rs or a
// filter over it.
func exportMediaStore(t *testing.T, ctx context.Context, reads repository.ReadModelStore) string {
	t.Helper()
	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(reads).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gedcomgo.Version70}); err != nil {
		t.Fatalf("export: %v", err)
	}
	return buf.String()
}

// photo is a media item of owner at places, the first one its own.
func photo(ownerType string, owner uuid.UUID, title string, places ...domain.MediaPlace) *repository.MediaReadModel {
	return &repository.MediaReadModel{ID: uuid.New(), EntityType: ownerType, EntityID: owner, Title: title, MediaType: domain.MediaPhoto,
		FactType: places[0].FactType, FactID: places[0].FactID, CitationID: places[0].CitationID, MorePlaces: places[1:],
		Files: []domain.MediaFile{{Path: title + ".jpg", Format: "image/jpeg"}}, Version: 1}
}

// Media under a life event that export writes into the record's own BIRT, DEAT
// or MARR is linked there, so a re-import places it under the record's event
// and no longer under a life event; a second round trip changes nothing. A
// photo under both is linked there once, by the link of its first place, with
// its crop.
func TestRoundTrip_MediaUnderEventWrittenIntoTheRecords(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	for _, tt := range []struct {
		name      string
		ownerType string
		factType  domain.FactType
		event     repository.EventReadModel
		tag       string
	}{
		{"birth with notes", "person", domain.FactPersonBirth, repository.EventReadModel{Notes: "Midwife's record"}, "BIRT"},
		{"birth holding the record's age", "person", domain.FactPersonBirth, repository.EventReadModel{Age: "0y", HoldsRecordDetail: true}, "BIRT"},
		{"death with a cause", "person", domain.FactPersonDeath, repository.EventReadModel{Cause: "Fever"}, "DEAT"},
		{"marriage holding the record's address", "family", domain.FactFamilyMarriage,
			repository.EventReadModel{Address: &domain.Address{Line1: "Town hall"}, HoldsRecordDetail: true}, "MARR"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rs := memory.NewReadModelStore()
			person := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "A", Surname: "B", BirthDateRaw: "1850", DeathDateRaw: "1900", Version: 1}
			mustSave(t, rs.SavePerson(ctx, main, person))
			family := &repository.FamilyReadModel{ID: uuid.New(), GedcomXref: "@F1@", Partner1ID: &person.ID, RelationshipType: domain.RelationMarriage, MarriageDateRaw: "1875", Version: 1}
			mustSave(t, rs.SaveFamily(ctx, main, family))
			owner, head := person.ID, "0 @I1@ INDI"
			if tt.ownerType == "family" {
				owner, head = family.ID, "0 @F1@ FAM"
			}
			event := tt.event
			event.ID, event.OwnerType, event.OwnerID, event.FactType = uuid.New(), tt.ownerType, owner, tt.factType
			mustSave(t, rs.SaveEvent(ctx, main, &event))
			onRecord := domain.MediaPlace{FactType: tt.factType, FactID: &owner}
			onEvent := domain.MediaPlace{FactType: tt.factType, FactID: &event.ID}
			both := photo(tt.ownerType, owner, "Both", onEvent, onRecord)
			both.CropLeft, both.CropTop, both.CropWidth, both.CropHeight = new(1), new(2), new(30), new(40)
			for _, m := range []*repository.MediaReadModel{
				photo(tt.ownerType, owner, "Record", onRecord), photo(tt.ownerType, owner, "Event", onEvent), both,
			} {
				mustSave(t, rs.SaveMedia(ctx, main, m))
			}

			out := exportMediaStore(t, ctx, rs)
			wantLinks := []string{tt.tag + ".OBJE Both", tt.tag + ".OBJE Event", tt.tag + ".OBJE Record"}
			for _, stage := range []string{"first", "second"} {
				if got := mediaLinkPaths(t, out, head); !slices.Equal(got, wantLinks) {
					t.Errorf("%s export links = %q, want %q:\n%s", stage, got, wantLinks, out)
				}
				if strings.Count(out, "\n3 CROP\n") != 1 || strings.Contains(out, "_LINK_ORDER") {
					t.Errorf("%s export wants one CROP and no link number:\n%s", stage, out)
				}
				_, next, again := importAndExportStore(t, out, gedcomgo.Version70)
				place := tt.ownerType + " > record " + string(tt.factType)
				places := mediaPlaces(t, again)
				for _, title := range []string{"Record", "Event", "Both"} {
					if places[title] != place {
						t.Errorf("%s re-import places %s at %q, want %q", stage, title, places[title], place)
					}
				}
				out = next
			}
		})
	}
}

// Two items of one media group with a crop each, as a person merge keeps
// them, are both linked when their places are written into one BIRT or onto
// the record: neither crop is lost, also on a second round trip.
func TestRoundTrip_TwoItemsOfOneRecordInOnePlaceKeepTheirCrops(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	personID, eventID, deleted := uuid.New(), uuid.New(), uuid.New()
	for _, tt := range []struct {
		name          string
		first, second domain.MediaPlace
		link          string
	}{
		{"record birth and a birth event written into it", domain.MediaPlace{FactType: domain.FactPersonBirth, FactID: &personID},
			domain.MediaPlace{FactType: domain.FactPersonBirth, FactID: &eventID}, "BIRT.OBJE Photo"},
		{"record and a deleted event", domain.MediaPlace{},
			domain.MediaPlace{FactType: domain.FactPersonBirth, FactID: &deleted}, "OBJE Photo"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rs := memory.NewReadModelStore()
			mustSave(t, rs.SavePerson(ctx, main, &repository.PersonReadModel{ID: personID, GedcomXref: "@I1@", GivenName: "A", Surname: "B", BirthDateRaw: "1850", Version: 1}))
			mustSave(t, rs.SaveEvent(ctx, main, &repository.EventReadModel{ID: eventID, OwnerType: "person", OwnerID: personID, FactType: domain.FactPersonBirth, Notes: "Midwife's record"}))
			group := uuid.New()
			for i, place := range []domain.MediaPlace{tt.first, tt.second} {
				m := photo("person", personID, "Photo", place)
				m.GroupID = &group
				m.CropLeft, m.CropTop, m.CropWidth, m.CropHeight = new(10+i), new(2), new(30), new(40)
				mustSave(t, rs.SaveMedia(ctx, main, m))
			}

			out := exportMediaStore(t, ctx, rs)
			for _, stage := range []string{"first", "second"} {
				if got := mediaLinkPaths(t, out, "0 @I1@ INDI"); !slices.Equal(got, []string{tt.link, tt.link}) {
					t.Errorf("%s export links = %q, want two %q", stage, got, tt.link)
				}
				for _, left := range []string{"LEFT 10\n", "LEFT 11\n"} {
					if strings.Count(out, left) != 1 {
						t.Errorf("%s export wants %q once:\n%s", stage, left, out)
					}
				}
				_, out, _ = importAndExportStore(t, out, gedcomgo.Version70)
			}
		})
	}
}

// Media under a citation the exporting user may not see, being private itself
// or citing a private source, stays shown, as the item has a mark of its own:
// its link is on the person's record, once, and the export holds nothing of
// the citation. An owner's export links it under the citation. A life event
// has no mark of its own: it is hidden only with its owner, and so are the
// owner's media (TestExport_MediaHiddenFromThePrincipalIsLeftOut).
func TestExport_MediaUnderHiddenCitation(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	rs := memory.NewReadModelStore()
	person := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "Dorian", Surname: "Hollis", BirthDateRaw: "1850", DeathEvidence: true, Version: 1}
	mustSave(t, rs.SavePerson(ctx, main, person))
	open := &repository.SourceReadModel{ID: uuid.New(), Title: "Open register", Version: 1}
	private := &repository.SourceReadModel{ID: uuid.New(), Title: "Hidden register", Restriction: "confidential", Version: 1}
	mustSave(t, rs.SaveSource(ctx, main, open))
	mustSave(t, rs.SaveSource(ctx, main, private))
	cite := func(source uuid.UUID, page string, restriction domain.Restriction) domain.MediaPlace {
		c := &repository.CitationReadModel{ID: uuid.New(), SourceID: source, FactType: domain.FactPersonBirth,
			FactOwnerID: person.ID, FactID: &person.ID, Page: page, Restriction: restriction, Version: 1}
		mustSave(t, rs.SaveCitation(ctx, main, c))
		return domain.MediaPlace{CitationID: &c.ID}
	}
	shown := cite(open.ID, "p. 1", "")
	hidden := cite(open.ID, "Hidden page", "confidential")
	ofHidden := cite(private.ID, "p. 3", "")
	for _, m := range []*repository.MediaReadModel{
		photo("person", person.ID, "Shown", shown),
		photo("person", person.ID, "Private citation", hidden),
		photo("person", person.ID, "Private source", ofHidden),
		photo("person", person.ID, "Record too", hidden, domain.MediaPlace{}),
	} {
		mustSave(t, rs.SaveMedia(ctx, main, m))
	}

	for _, tt := range []struct {
		name      string
		principal repository.Principal
		want      []string
		hides     bool
	}{
		{"visitor", repository.Principal{Role: repository.RoleViewer, Anonymous: true},
			[]string{"BIRT.SOUR.OBJE Shown", "OBJE Private citation", "OBJE Private source", "OBJE Record too"}, true},
		{"owner", repository.Principal{Role: repository.RoleOwner},
			[]string{"BIRT.SOUR.OBJE Private citation", "BIRT.SOUR.OBJE Private source", "BIRT.SOUR.OBJE Record too", "BIRT.SOUR.OBJE Shown", "OBJE Record too"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := exportMediaStore(t, repository.ContextWithPrincipal(ctx, tt.principal), query.NewPrivacyStore(rs))
			if got := mediaLinkPaths(t, out, "0 @I1@ INDI"); !slices.Equal(got, tt.want) {
				t.Errorf("links = %q, want %q:\n%s", got, tt.want, out)
			}
			for _, text := range []string{"Hidden page", "Hidden register"} {
				if got := strings.Contains(out, text); got == tt.hides {
					t.Errorf("export holds %q = %v, want %v:\n%s", text, got, !tt.hides, out)
				}
			}
		})
	}
}

// Media placed under a citation since moved to another person, which the API
// allows, is linked from its own owner's record, not from the citation's new
// owner.
func TestExport_MediaUnderCitationMovedToAnotherPerson(t *testing.T) {
	const data = `0 HEAD
1 GEDC
2 VERS 7.0
0 @O1@ OBJE
1 FILE census.jpg
2 FORM image/jpeg
2 TITL Census
0 @S1@ SOUR
1 TITL Register
0 @I1@ INDI
1 NAME John /Doe/
1 BIRT
2 DATE 1900
2 SOUR @S1@
3 PAGE p. 7
3 OBJE @O1@
0 @I2@ INDI
1 NAME Jane /Doe/
1 BIRT
2 DATE 1902
0 TRLR
`
	ctx, main := context.Background(), domain.MainBranchID
	rs := memory.NewReadModelStore()
	h := command.NewHandler(memory.NewEventStore(), rs)
	if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(data)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	persons, _, err := rs.ListPersons(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListPersons: %v", err)
	}
	jane := slices.IndexFunc(persons, func(p repository.PersonReadModel) bool { return p.GivenName == "Jane" })
	citations, _, err := rs.ListCitations(ctx, repository.ListOptions{Limit: 10})
	if err != nil || len(citations) != 1 || jane < 0 {
		t.Fatalf("persons = %+v, citations = %+v, %v; want Jane and one citation", persons, citations, err)
	}
	if got := mediaLinkPaths(t, exportMediaStore(t, ctx, rs), "0 @I1@ INDI"); !slices.Equal(got, []string{"BIRT.SOUR.OBJE Census"}) {
		t.Fatalf("links before the move = %q, want it under the citation", got)
	}
	if _, err := h.UpdateCitation(ctx, command.UpdateCitationInput{ID: citations[0].ID, FactOwnerID: &persons[jane].ID, Version: citations[0].Version}); err != nil {
		t.Fatalf("UpdateCitation: %v", err)
	}
	if moved, err := rs.GetCitation(ctx, main, citations[0].ID); err != nil || moved == nil || moved.FactOwnerID != persons[jane].ID {
		t.Fatalf("moved citation = %+v, %v; want Jane's", moved, err)
	}

	out := exportMediaStore(t, ctx, rs)
	if got := mediaLinkPaths(t, out, "0 @I1@ INDI"); !slices.Equal(got, []string{"OBJE Census"}) {
		t.Errorf("John's links = %q, want one on his record:\n%s", got, out)
	}
	if got := mediaLinkPaths(t, out, "0 @I2@ INDI"); len(got) != 0 {
		t.Errorf("Jane's links = %q, want none:\n%s", got, out)
	}
	if !slices.Contains(recordOf(out, "0 @I2@ INDI"), "3 PAGE p. 7") {
		t.Errorf("Jane's birth lacks the moved citation:\n%s", out)
	}
}

// An import reads a record's own OBJE link before those under its events and
// citations, wherever it stands in the file: it is the item's first place and
// gives it its title and crop, as the README says.
func TestImport_RecordLevelLinkIsReadFirst(t *testing.T) {
	link := func(level, title string) string {
		next := string(level[0] + 1)
		return level + " OBJE @O1@\n" + next + " TITL " + title + "\n"
	}
	below := func(tag string) string {
		return "1 " + tag + "\n2 DATE 1900\n" + link("2", "Event") + "2 SOUR @S1@\n" + link("3", "Citation") + "1 SOUR @S1@\n" + link("2", "Record citation")
	}
	const head = "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @O1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n2 TITL Photo\n0 @S1@ SOUR\n1 TITL Register\n"
	last := link("1", "Own link") + "2 CROP\n3 LEFT 1\n3 TOP 2\n3 WIDTH 30\n3 HEIGHT 40\n"
	for _, tt := range []struct{ name, data string }{
		{"person", head + "0 @I1@ INDI\n1 NAME A /B/\n" + below("BIRT") + last + "0 TRLR\n"},
		{"family", head + "0 @I1@ INDI\n1 NAME A /B/\n1 FAMS @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n" + below("MARR") + last + "0 TRLR\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, rs := importAndExportStore(t, tt.data, gedcomgo.Version70)
			media, err := rs.ListAllMedia(context.Background(), domain.MainBranchID)
			if err != nil || len(media) != 1 {
				t.Fatalf("media = %+v, %v; want one item", media, err)
			}
			m := media[0]
			if m.EntityType != tt.name || m.Title != "Own link" || m.CropLeft == nil || *m.CropLeft != 1 {
				t.Errorf("item = %+v, want the %s's with the title and crop of its own link", m, tt.name)
			}
			if places := m.Places(); len(places) != 4 || !places[0].Equal(domain.MediaPlace{}) {
				t.Errorf("places = %+v, want four, the record first", places)
			}
		})
	}
}
