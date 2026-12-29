package command_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// mediaGedcom has an OBJE record linked from a person, a family and a source,
// and one linked from nothing (#1435).
const mediaGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 RESN CONFIDENTIAL
1 FILE photos/wedding.jpg
2 FORM image/jpeg
3 MEDI PHOTO
2 TITL Wedding
0 @M2@ OBJE
1 FILE scans/unused.pdf
2 FORM application/pdf
2 TITL Unused
0 @S1@ SOUR
1 TITL Register
1 OBJE @M1@
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
1 OBJE @M1@
0 @F1@ FAM
1 HUSB @I1@
1 OBJE @M1@
0 TRLR
`

func TestImportGedcom_MediaOneItemPerOwner(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.MediaImported != 3 {
		t.Errorf("MediaImported = %d, want 3 (one per owner of @M1@)", result.MediaImported)
	}
	if !slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "@M2@") }) {
		t.Errorf("warnings %q lack the unlinked @M2@", result.Warnings)
	}

	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	families, _, _ := readStore.ListFamilies(ctx, repository.DefaultListOptions())
	sources, _, _ := readStore.ListSources(ctx, repository.DefaultListOptions())
	if len(persons) != 1 || len(families) != 1 || len(sources) != 1 {
		t.Fatalf("imported %d persons, %d families, %d sources; want 1 each", len(persons), len(families), len(sources))
	}
	for _, owner := range []struct {
		entityType string
		id         uuid.UUID
	}{{"person", persons[0].ID}, {"family", families[0].ID}, {"source", sources[0].ID}} {
		media, _, err := readStore.ListMediaForEntity(ctx, owner.entityType, owner.id, repository.DefaultListOptions())
		if err != nil || len(media) != 1 {
			t.Fatalf("%s media = %d, %v; want 1", owner.entityType, len(media), err)
		}
		m := media[0]
		if m.Title != "Wedding" || m.MediaType != domain.MediaPhoto || m.GedcomXref != "@M1@" ||
			len(m.Files) != 1 || m.Files[0].Path != "photos/wedding.jpg" || !m.Restriction.IsPrivate() {
			t.Errorf("%s media = %+v, want the private Wedding photo of @M1@", owner.entityType, m)
		}
		if len(m.MorePlaces) != 0 {
			t.Errorf("%s media places = %+v, want only its record (two links there are one place)", owner.entityType, m.MorePlaces)
		}
	}
}

// nestedMediaGedcom links OBJE records below record level, under events, an
// attribute and citations, and describes media inline at record level and
// under an event (#1479). @M5@ is linked from John twice.
const nestedMediaGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @M1@ OBJE
1 FILE birth.jpg
2 FORM jpg
2 TITL Birth certificate
0 @M2@ OBJE
1 FILE occupation.jpg
2 FORM jpg
2 TITL Work photo
0 @M3@ OBJE
1 FILE marriage.jpg
2 FORM jpg
2 TITL Marriage record
0 @M4@ OBJE
1 FILE census.jpg
2 FORM jpg
2 TITL Census page
0 @M5@ OBJE
1 FILE portrait.jpg
2 FORM jpg
2 TITL Portrait
0 @M6@ OBJE
1 FILE banns.jpg
2 FORM jpg
2 TITL Banns
0 @S1@ SOUR
1 TITL Census
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M5@
1 OBJE
2 FILE photos/john.jpg
3 FORM jpg
2 TITL John at ten
1 BIRT
2 DATE 1900
2 OBJE @M1@
2 OBJE @M5@
2 OBJE
3 FILE scans/baptism.pdf
4 FORM pdf
3 TITL Baptism entry
1 OCCU Farmer
2 OBJE @M2@
1 RESI
2 SOUR @S1@
3 OBJE @M4@
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 OBJE @M3@
1 SOUR @S1@
2 OBJE @M6@
0 TRLR
`

func TestImportGedcom_MediaBelowRecordLevelAndInline(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(nestedMediaGedcom)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "linked to no") }) {
		t.Errorf("warnings %q report a linked record as unlinked", result.Warnings)
	}
	if result.MediaImported != 8 {
		t.Errorf("MediaImported = %d, want 8", result.MediaImported)
	}

	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	families, _, _ := readStore.ListFamilies(ctx, repository.DefaultListOptions())
	if len(persons) != 1 || len(families) != 1 {
		t.Fatalf("imported %d persons, %d families; want 1 each", len(persons), len(families))
	}
	titles := func(entityType string, id uuid.UUID) map[string]repository.MediaReadModel {
		media, _, err := readStore.ListMediaForEntity(ctx, entityType, id, repository.DefaultListOptions())
		if err != nil {
			t.Fatalf("ListMediaForEntity(%s): %v", entityType, err)
		}
		byTitle := make(map[string]repository.MediaReadModel, len(media))
		for _, m := range media {
			byTitle[m.Title] = m
		}
		if len(byTitle) != len(media) {
			t.Errorf("%s holds %d items under %d titles, want one item per title", entityType, len(media), len(byTitle))
		}
		return byTitle
	}

	person := titles("person", persons[0].ID)
	for title, xref := range map[string]string{
		"Birth certificate": "@M1@", // under an event
		"Work photo":        "@M2@", // under an attribute
		"Census page":       "@M4@", // under an event's citation
		"Portrait":          "@M5@", // at record level and under an event
	} {
		if person[title].GedcomXref != xref {
			t.Errorf("person item %q = %+v, want the item of %s", title, person[title], xref)
		}
	}
	for title, path := range map[string]string{"John at ten": "photos/john.jpg", "Baptism entry": "scans/baptism.pdf"} {
		m, ok := person[title]
		if !ok || m.GedcomXref != "" || len(m.Files) != 1 || m.Files[0].Path != path || m.Format == "" {
			t.Errorf("person inline item %q = %+v, want %s with its format and no xref", title, m, path)
		}
	}
	if len(person) != 6 {
		t.Errorf("person holds %d items, want 6", len(person))
	}

	family := titles("family", families[0].ID)
	if family["Marriage record"].GedcomXref != "@M3@" || family["Banns"].GedcomXref != "@M6@" || len(family) != 2 {
		t.Errorf("family items = %+v, want @M3@ (under an event) and @M6@ (under a citation)", family)
	}

	// Each item keeps where its link sat (#1753): the birth and marriage held
	// on the records, the attribute, and the citation under the residence.
	personID, familyID := persons[0].ID, families[0].ID
	residence, err := readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonResidence, personID)
	if err != nil || len(residence) != 1 {
		t.Fatalf("residence citations = %+v, %v; want 1", residence, err)
	}
	familyCitations, err := readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactFamilyGeneral, familyID)
	if err != nil || len(familyCitations) != 1 {
		t.Fatalf("family citations = %+v, %v; want 1", familyCitations, err)
	}
	attributes, err := readStore.ListAttributesForPerson(ctx, domain.MainBranchID, personID)
	if err != nil || len(attributes) != 1 {
		t.Fatalf("attributes = %+v, %v; want 1", attributes, err)
	}
	type position struct {
		factType           domain.FactType
		factID, citationID *uuid.UUID
	}
	at := func(m repository.MediaReadModel) position { return position{m.FactType, m.FactID, m.CitationID} }
	for _, tc := range []struct {
		title string
		item  repository.MediaReadModel
		want  position
	}{
		{"Birth certificate", person["Birth certificate"], position{domain.FactPersonBirth, &personID, nil}},
		{"Baptism entry", person["Baptism entry"], position{domain.FactPersonBirth, &personID, nil}},
		{"Work photo", person["Work photo"], position{domain.FactPersonOccupation, &attributes[0].ID, nil}},
		{"Census page", person["Census page"], position{"", nil, &residence[0].ID}},
		{"Portrait", person["Portrait"], position{}},
		{"John at ten", person["John at ten"], position{}},
		{"Marriage record", family["Marriage record"], position{domain.FactFamilyMarriage, &familyID, nil}},
		{"Banns", family["Banns"], position{"", nil, &familyCitations[0].ID}}, // under the family record's own SOUR (#1581)
	} {
		if got := at(tc.item); got.factType != tc.want.factType || !equalID(got.factID, tc.want.factID) || !equalID(got.citationID, tc.want.citationID) {
			t.Errorf("%s position = %+v, want %+v", tc.title, got, tc.want)
		}
	}
	// Portrait's second link, under the birth, is its other place (#1973).
	if more := person["Portrait"].MorePlaces; len(more) != 1 || more[0].FactType != domain.FactPersonBirth || !equalID(more[0].FactID, &personID) || more[0].CitationID != nil {
		t.Errorf("Portrait more places = %+v, want the birth", more)
	}
	for title, m := range person {
		if title != "Portrait" && len(m.MorePlaces) != 0 {
			t.Errorf("%s more places = %+v, want none", title, m.MorePlaces)
		}
	}
}

// equalID reports whether a and b are both nil or the same ID.
func equalID(a, b *uuid.UUID) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// failingStreamStore fails every append to streams of one type.
type failingStreamStore struct {
	*memory.EventStore
	streamType string
}

func (s failingStreamStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if streamType == s.streamType {
		return io.ErrUnexpectedEOF
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func TestImportGedcom_MediaAppendFailureWarns(t *testing.T) {
	ctx := context.Background()
	handler := command.NewHandler(failingStreamStore{memory.NewEventStore(), "media"}, memory.NewReadModelStore())

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.MediaImported != 0 {
		t.Errorf("MediaImported = %d, want 0", result.MediaImported)
	}
	if !slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "Failed to import media @M1@") }) {
		t.Errorf("warnings %q lack the failed media", result.Warnings)
	}
}

func TestImportGedcom_MediaSkipsFailedOwner(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(failingStreamStore{memory.NewEventStore(), "source"}, readStore)

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.SourcesImported != 0 || result.MediaImported != 2 {
		t.Errorf("SourcesImported = %d, MediaImported = %d; want 0 and 2 (person and family only)", result.SourcesImported, result.MediaImported)
	}
	if !slices.ContainsFunc(result.Warnings, func(w string) bool {
		return strings.Contains(w, "Media @M1@") && strings.Contains(w, "source") && strings.Contains(w, "failed to import")
	}) {
		t.Errorf("warnings %q lack the media skipped for the failed source", result.Warnings)
	}
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if len(persons) != 1 {
		t.Fatalf("imported %d persons, want 1", len(persons))
	}
	media, _, err := readStore.ListMediaForEntity(ctx, "person", persons[0].ID, repository.DefaultListOptions())
	if err != nil || len(media) != 1 {
		t.Errorf("person media = %d, %v; want 1", len(media), err)
	}
}

// failingStreamOnce fails the next append to one stream, then appends as usual.
type failingStreamOnce struct {
	*memory.EventStore
	streamID *uuid.UUID
}

func (s failingStreamOnce) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if s.streamID != nil && *s.streamID == streamID {
		*s.streamID = uuid.Nil
		return io.ErrUnexpectedEOF
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

// AppendStreams fails the whole call when any entry names the stream.
func (s failingStreamOnce) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	for _, a := range appends {
		if s.streamID != nil && *s.streamID == a.StreamID {
			*s.streamID = uuid.Nil
			return io.ErrUnexpectedEOF
		}
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// groupMedia returns the items of the group of the media of person, family and
// source in mediaGedcom, failing unless they are one group of three.
func groupMedia(t *testing.T, ctx context.Context, readStore repository.ReadModelStore) []repository.MediaReadModel {
	t.Helper()
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	media, _, _ := readStore.ListMediaForEntity(ctx, "person", persons[0].ID, repository.DefaultListOptions())
	if len(media) != 1 || media[0].GroupID == nil {
		t.Fatalf("person media = %+v, want one item in a group", media)
	}
	group, err := readStore.ListMediaInGroup(ctx, domain.MainBranchID, *media[0].GroupID)
	if err != nil || len(group) != 3 {
		t.Fatalf("group = %d items, %v; want 3", len(group), err)
	}
	return group
}

// The items an import makes of one OBJE record change their private mark
// together; an item of a record linked once is in no group (#1478).
func TestUpdateMedia_PrivateMarkCoversTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	gedcomText := strings.Replace(mediaGedcom, "0 @S1@ SOUR", "0 @M3@ OBJE\n1 FILE solo.jpg\n2 FORM jpg\n0 @S1@ SOUR\n1 OBJE @M3@", 1)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(gedcomText)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	sources, _, _ := readStore.ListSources(ctx, repository.DefaultListOptions())
	sourceMedia, _, _ := readStore.ListMediaForEntity(ctx, "source", sources[0].ID, repository.DefaultListOptions())
	for _, m := range sourceMedia {
		if (m.GedcomXref == "@M3@") != (m.GroupID == nil) {
			t.Errorf("media %s group = %v; want a group for @M1@ only", m.GedcomXref, m.GroupID)
		}
	}

	for _, private := range []bool{false, true} {
		first := groupMedia(t, ctx, readStore)[0]
		if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: first.ID, Private: &private, Version: first.Version}); err != nil {
			t.Fatalf("UpdateMedia: %v", err)
		}
		for _, m := range groupMedia(t, ctx, readStore) {
			if m.Restriction.IsPrivate() != private {
				t.Errorf("after marking private %v: item of %s %s has restriction %q", private, m.EntityType, m.EntityID, m.Restriction)
			}
		}
	}
}

// Editing the title or description of one item of a group changes it for
// every owner, as the items show the same file (#1868); an edit of something
// else leaves the copies' own title and description as they are.
func TestUpdateMedia_TitleAndDescriptionCoverTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	// The family's link gives its item its own title and description (#1584).
	gedcomText := strings.Replace(mediaGedcom, "1 HUSB @I1@\n1 OBJE @M1@\n", "1 HUSB @I1@\n1 OBJE @M1@\n2 TITL Family copy\n2 NOTE Family note\n", 1)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(gedcomText)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	group := groupMedia(t, ctx, readStore)
	i := slices.IndexFunc(group, func(m repository.MediaReadModel) bool { return m.EntityType == "person" })
	if i < 0 {
		t.Fatalf("group = %+v, want a person's item", group)
	}
	target := group[i]
	if !slices.ContainsFunc(group, func(m repository.MediaReadModel) bool {
		return m.EntityType == "family" && m.Title == "Family copy" && m.Description == "Family note"
	}) {
		t.Fatalf("group = %+v, want the family's item titled and described by its link", group)
	}
	type text struct{ title, description string }
	before := make(map[uuid.UUID]text, len(group))
	for _, m := range group {
		before[m.ID] = text{m.Title, m.Description}
	}

	// The form sends every field: an unchanged title and description are not
	// given to the copies, and every item keeps its own.
	cropLeft := 5
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: target.ID, Title: &target.Title, Description: command.Set(target.Description),
		CropLeft: command.Set(cropLeft), Version: target.Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if got := (text{m.Title, m.Description}); got != before[m.ID] {
			t.Errorf("item of %s = %+v, want %+v kept by an edit of another field", m.EntityType, got, before[m.ID])
		}
	}

	target = groupItem(t, ctx, readStore, target.ID)
	title, description := "City directory, 1923", "Lists the household."
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: target.ID, Title: &title, Description: command.Set(description), Version: target.Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if m.Title != title || m.Description != description {
			t.Errorf("item of %s = %q, %q; want %q, %q", m.EntityType, m.Title, m.Description, title, description)
		}
	}
}

// Rolling a group item back to an earlier title and description gives them
// to the whole group.
func TestRollbackMedia_TitleAndDescriptionCoverTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	target := groupMedia(t, ctx, readStore)[0]
	var firstVersion int64
	for _, title := range []string{"First", "Second"} {
		m := groupItem(t, ctx, readStore, target.ID)
		result, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{
			ID: target.ID, Title: &title, Description: command.Set(title + " note"), Version: m.Version,
		})
		if err != nil {
			t.Fatalf("UpdateMedia: %v", err)
		}
		if title == "First" {
			firstVersion = result.Version
		}
	}

	if _, err := handler.RollbackMedia(ctx, target.ID, firstVersion); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if m.Title != "First" || m.Description != "First note" {
			t.Errorf("item of %s = %q, %q; want %q, %q after the rollback", m.EntityType, m.Title, m.Description, "First", "First note")
		}
	}
}

// Rolling back to before the group had a description clears it on every
// copy, the rolled-back item included.
func TestRollbackMedia_DescriptionRemovalCoversTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	target := groupMedia(t, ctx, readStore)[0]
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: target.ID, Description: command.Set("note"), Version: target.Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}

	if _, err := handler.RollbackMedia(ctx, target.ID, target.Version); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if m.Description != "" {
			t.Errorf("item of %s description = %q, want it cleared by the rollback", m.EntityType, m.Description)
		}
	}
}

// groupItem returns the media item id, failing when it is gone.
func groupItem(t *testing.T, ctx context.Context, readStore repository.ReadModelStore, id uuid.UUID) repository.MediaReadModel {
	t.Helper()
	m, err := readStore.GetMedia(ctx, domain.MainBranchID, id)
	if err != nil || m == nil {
		t.Fatalf("GetMedia(%s) = %v, %v", id, m, err)
	}
	return *m
}

// A failed append to one group item leaves the whole group as it was, the
// item the mark was sent for included (ADR-014), and the mark can be sent
// again.
func TestUpdateMedia_FailedGroupMarkWritesNothing(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	failing := failingStreamOnce{memory.NewEventStore(), new(uuid.UUID)}
	handler := command.NewHandler(failing, readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	group := groupMedia(t, ctx, readStore)
	target := slices.IndexFunc(group, func(m repository.MediaReadModel) bool { return m.EntityType == "person" })
	other := (target + 1) % len(group)
	*failing.streamID = group[other].ID
	before, err := failing.ReadAll(ctx, 0, 10000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}

	public := false
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: group[target].ID, Private: &public, Version: group[target].Version}); err == nil {
		t.Fatal("UpdateMedia succeeded, want the failed append of the other item")
	}
	after, _ := failing.ReadAll(ctx, 0, 10000)
	if len(after) != len(before) {
		t.Errorf("event log grew from %d to %d events, want no events from the failed update", len(before), len(after))
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if !m.Restriction.IsPrivate() {
			t.Errorf("item of %s has restriction %q, want it still private after the failure", m.EntityType, m.Restriction)
		}
	}

	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: group[target].ID, Private: &public, Version: group[target].Version}); err != nil {
		t.Fatalf("resent UpdateMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if m.Restriction.IsPrivate() {
			t.Errorf("item of %s has restriction %q, want none private", m.EntityType, m.Restriction)
		}
	}
}

// A group left out of step is repaired when the mark is sent again, though
// the item it is sent for is unchanged then.
func TestUpdateMedia_ResentPrivateMarkRepairsTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	eventStore := memory.NewEventStore()
	handler := command.NewHandler(eventStore, readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	group := groupMedia(t, ctx, readStore)

	// Unmark one item below the command layer, leaving the group out of step.
	stray := group[0]
	event := domain.NewMediaUpdated(stray.ID, map[string]any{"restriction": string(stray.Restriction.WithPrivate(false))})
	if err := eventStore.Append(ctx, stray.ID, "Media", []domain.Event{event}, stray.Version, repository.MainScope); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := repository.NewProjector(readStore, nil).Project(ctx, event, stray.Version+1, domain.MainBranchID); err != nil {
		t.Fatalf("Project: %v", err)
	}

	if m, _ := readStore.GetMedia(ctx, domain.MainBranchID, stray.ID); m == nil || m.Restriction.IsPrivate() {
		t.Fatalf("stray = %+v, want it unmarked before the resend", m)
	}

	// The target is still private, so the resend changes only the stray.
	private := true
	target := group[1]
	result, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: target.ID, Private: &private, Version: target.Version})
	if err != nil {
		t.Fatalf("resent UpdateMedia: %v", err)
	}
	if result.Version != target.Version {
		t.Errorf("result.Version = %d, want the unchanged item's own version %d", result.Version, target.Version)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if !m.Restriction.IsPrivate() {
			t.Errorf("item of %s has restriction %q, want all private after the resend", m.EntityType, m.Restriction)
		}
	}
}

// Rolling a group item back to a version with another private mark gives the
// mark to the whole group.
func TestRollbackMedia_PrivateMarkCoversTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	target := groupMedia(t, ctx, readStore)[0].ID
	var privateVersion int64
	for _, private := range []bool{false, true, false} {
		m, _ := readStore.GetMedia(ctx, domain.MainBranchID, target)
		result, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: target, Private: &private, Version: m.Version})
		if err != nil {
			t.Fatalf("UpdateMedia: %v", err)
		}
		if private {
			privateVersion = result.Version
		}
	}

	if _, err := handler.RollbackMedia(ctx, target, privateVersion); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if !m.Restriction.IsPrivate() {
			t.Errorf("item of %s has restriction %q, want private after the rollback", m.EntityType, m.Restriction)
		}
	}
}

// Rolling an imported private item back to version 1 makes it and its group
// private again after an editor unmarked them (#1508).
func TestRollbackMedia_ToImportedVersionRestoresThePrivateMark(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	target := groupMedia(t, ctx, readStore)[0]
	public := false
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: target.ID, Private: &public, Version: target.Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if m.Restriction.IsPrivate() {
			t.Fatalf("item of %s has restriction %q, want none private before the rollback", m.EntityType, m.Restriction)
		}
	}

	if _, err := handler.RollbackMedia(ctx, target.ID, 1); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	if m, _ := readStore.GetMedia(ctx, domain.MainBranchID, target.ID); m == nil || !m.Restriction.IsPrivate() {
		t.Errorf("rolled back item = %+v, want it private", m)
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if !m.Restriction.IsPrivate() {
			t.Errorf("item of %s has restriction %q, want private after the rollback", m.EntityType, m.Restriction)
		}
	}
}

// survivorMediaCount imports ged into a fresh store and returns the number of
// media items the person named given holds, with that store.
func survivorMediaCount(t *testing.T, ged, given string) (int, *memory.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	for _, p := range persons {
		if p.GivenName == given {
			media, _, err := readStore.ListMediaForEntity(ctx, "person", p.ID, repository.DefaultListOptions())
			if err != nil {
				t.Fatalf("ListMediaForEntity: %v", err)
			}
			return len(media), readStore
		}
	}
	t.Fatalf("no person named %s in\n%s", given, ged)
	return 0, nil
}

func exportGedcom(t *testing.T, readStore repository.ReadModelStore) string {
	t.Helper()
	var buf strings.Builder
	if _, err := gedcom.NewExporter(readStore).Export(context.Background(), &buf); err != nil {
		t.Fatalf("Export: %v", err)
	}
	return buf.String()
}

// Merging two people who both link one OBJE record leaves the survivor with
// one item of its group (#2044); export and re-import give the survivor the
// same number of items for that photo on every round trip (#1507).
func TestImportGedcom_MergedSharedMediaRoundTripIsStable(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
2 TITL Reunion
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
0 @I2@ INDI
1 NAME Johnny /Doe/
1 OBJE @M1@
0 TRLR
`
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if len(persons) != 2 {
		t.Fatalf("imported %d persons, want 2", len(persons))
	}
	survivor, merged := persons[0], persons[1]
	if survivor.GivenName != "John" {
		survivor, merged = merged, survivor
	}
	if _, err := handler.MergePersons(ctx, command.MergePersonsInput{
		SurvivorID: survivor.ID, MergedID: merged.ID, SurvivorVersion: survivor.Version, MergedVersion: merged.Version,
	}); err != nil {
		t.Fatalf("MergePersons: %v", err)
	}
	held, _, _ := readStore.ListMediaForEntity(ctx, "person", survivor.ID, repository.DefaultListOptions())
	if len(held) != 1 {
		t.Fatalf("survivor holds %d items after the merge, want 1", len(held))
	}

	first := exportGedcom(t, readStore)
	if n := strings.Count(first, "1 OBJE @O1@"); n != 1 {
		t.Errorf("export links @O1@ %d times, want once:\n%s", n, first)
	}
	count1, store1 := survivorMediaCount(t, first, "John")
	count2, _ := survivorMediaCount(t, exportGedcom(t, store1), "John")
	if count1 != 1 || count2 != count1 {
		t.Errorf("survivor holds %d items after one round trip and %d after two, want 1 both times", count1, count2)
	}
}

// referenceOnlyGedcom has one OBJE record, linked from one person, which an
// import keeps as a reference with no content.
const referenceOnlyGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
2 TITL Wedding
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
0 TRLR
`

// TestAttachMediaContent covers attaching a file to an imported reference
// (#1504): it fills the item in place once, and refuses everything else
// without changing it.
func TestAttachMediaContent(t *testing.T) {
	ctx := context.Background()
	events := memory.NewEventStore()
	reads := memory.NewReadModelStore()
	branches := memory.NewBranchStore()
	h := command.NewHandlerWithBranches(events, reads, branches, memory.NewSnapshotStore(events))
	if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(referenceOnlyGedcom)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	persons, _, _ := reads.ListPersons(ctx, repository.DefaultListOptions())
	if len(persons) != 1 {
		t.Fatalf("imported %d persons, want 1", len(persons))
	}
	items, _, _ := reads.ListMediaForEntity(ctx, "person", persons[0].ID, repository.DefaultListOptions())
	if len(items) != 1 {
		t.Fatalf("imported %d media items, want 1", len(items))
	}
	ref := items[0]

	refusals := []struct {
		name  string
		input command.AttachMediaContentInput
		want  error
	}{
		{"unknown item", command.AttachMediaContentInput{ID: uuid.New(), FileData: createTestJPEG()}, command.ErrMediaNotFound},
		{"empty file", command.AttachMediaContentInput{ID: ref.ID}, command.ErrInvalidInput},
		{"unsupported file", command.AttachMediaContentInput{ID: ref.ID, FileData: []byte("plain text")}, command.ErrInvalidInput},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := h.AttachMediaContent(ctx, tt.input); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}

	branch, err := h.CreateBranch(ctx, "research", "")
	if err != nil {
		t.Fatalf("create branch: %v", err)
	}
	if _, err := h.WithBranch(branch).AttachMediaContent(ctx, command.AttachMediaContentInput{ID: ref.ID, FileData: createTestJPEG()}); !errors.Is(err, command.ErrEventTypeNotBranchAware) {
		t.Errorf("attach on a branch: err = %v, want %v", err, command.ErrEventTypeNotBranchAware)
	}
	if unchanged, _ := reads.GetMedia(ctx, domain.MainBranchID, ref.ID); unchanged.Version != ref.Version || unchanged.FileSize != 0 {
		t.Fatalf("after the refusals: version %d, size %d; want %d and 0", unchanged.Version, unchanged.FileSize, ref.Version)
	}

	// A recorded size with no stored bytes is still reference-only, as the
	// API's has_content reports (#1732), so the attach must not be refused.
	sized, _ := reads.GetMedia(ctx, domain.MainBranchID, ref.ID)
	sized.FileSize = 4096
	if err := reads.SaveMedia(ctx, domain.MainBranchID, sized); err != nil {
		t.Fatalf("record a size with no bytes: %v", err)
	}

	jpegData := createTestJPEG()
	result, err := h.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: ref.ID, Filename: "wedding.jpg", FileData: jpegData})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	got, _ := reads.GetMedia(ctx, domain.MainBranchID, ref.ID)
	if result.Version != ref.Version+1 || got.Version != result.Version || got.FileSize != int64(len(jpegData)) ||
		got.MimeType != "image/jpeg" || got.Filename != "wedding.jpg" || !got.HasThumbnail {
		t.Errorf("attached = v%d (result v%d), %d bytes, %s, %q, thumbnail %v; want v%d, %d bytes, image/jpeg, wedding.jpg, a thumbnail",
			got.Version, result.Version, got.FileSize, got.MimeType, got.Filename, got.HasThumbnail, ref.Version+1, len(jpegData))
	}

	if _, err := h.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: ref.ID, FileData: jpegData}); !errors.Is(err, command.ErrMediaHasContent) {
		t.Errorf("second attach: err = %v, want %v", err, command.ErrMediaHasContent)
	}
}

// fileLessMediaGedcom has an OBJE record with no FILE and one, as Ancestry
// writes, whose FILE is empty (#1585).
const fileLessMediaGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @M1@ OBJE
0 @M2@ OBJE
1 FILE
2 FORM jpg
2 TITL Ancestry photo
0 @I1@ INDI
1 NAME A /B/
1 OBJE @M1@
1 OBJE @M2@
0 TRLR
`

// A record with no FILE imports as a document, with a warning naming it; one
// whose FILE is empty imports with no warning.
func TestImportGedcom_MediaWithoutFileReference(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(fileLessMediaGedcom)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.MediaImported != 2 {
		t.Errorf("MediaImported = %d, want 2", result.MediaImported)
	}
	warnsAbout := func(xref string) bool {
		return slices.ContainsFunc(result.Warnings, func(w string) bool {
			return strings.Contains(w, xref) && strings.Contains(w, "FILE")
		})
	}
	if !warnsAbout("@M1@") {
		t.Errorf("warnings %q lack @M1@'s missing FILE", result.Warnings)
	}
	if warnsAbout("@M2@") {
		t.Errorf("warnings %q name @M2@, whose FILE is empty but present", result.Warnings)
	}

	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if len(persons) != 1 {
		t.Fatalf("imported %d persons, want 1", len(persons))
	}
	media, _, err := readStore.ListMediaForEntity(ctx, "person", persons[0].ID, repository.DefaultListOptions())
	if err != nil {
		t.Fatalf("ListMediaForEntity: %v", err)
	}
	byXref := map[string]repository.MediaReadModel{}
	for _, m := range media {
		byXref[m.GedcomXref] = m
	}
	if m := byXref["@M1@"]; m.MediaType != domain.MediaDocument || len(m.Files) != 0 {
		t.Errorf("@M1@ = %+v, want a document with no files", m)
	}
	if m := byXref["@M2@"]; m.MediaType != domain.MediaDocument || len(m.Files) != 1 || m.Files[0].Path != "" {
		t.Errorf("@M2@ = %+v, want a document with one empty file reference", m)
	}
}

// An OBJE whose title is over the 500-character limit imports with its title
// shortened to fit, ending in "…", and kept whole at the start of its
// description, with a warning naming it (#1761). A title of 500 multi-byte
// characters imports unchanged (#1750).
func TestImportGedcom_MediaTitleOverLimitIsShortened(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)

	fits := strings.Repeat("é", 500)
	long := strings.Repeat("é", 501)
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM jpg\n2 TITL " + fits + "\n" +
		"0 @M2@ OBJE\n1 FILE b.jpg\n2 FORM jpg\n2 TITL " + long + "\n1 NOTE A record note.\n" +
		"0 @I1@ INDI\n1 NAME A /B/\n1 OBJE @M1@\n1 OBJE @M2@\n0 TRLR\n"
	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.MediaImported != 2 {
		t.Errorf("MediaImported = %d, want 2", result.MediaImported)
	}
	want := "Media @M2@ title is over 500 characters; shortened, with the full title kept at the start of its description"
	if !slices.Contains(result.Warnings, want) {
		t.Errorf("warnings %q lack %q", result.Warnings, want)
	}
	if slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "@M1@") }) {
		t.Errorf("warnings %q name @M1@, whose title fits", result.Warnings)
	}

	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if len(persons) != 1 {
		t.Fatalf("imported %d persons, want 1", len(persons))
	}
	media, _, err := readStore.ListMediaForEntity(ctx, "person", persons[0].ID, repository.DefaultListOptions())
	if err != nil {
		t.Fatalf("ListMediaForEntity: %v", err)
	}
	byXref := map[string]repository.MediaReadModel{}
	for _, m := range media {
		byXref[m.GedcomXref] = m
	}
	if m := byXref["@M1@"]; m.Title != fits || m.Description != "" {
		t.Errorf("@M1@ title %q, description %q; want the title unchanged and no description", m.Title, m.Description)
	}
	m, ok := byXref["@M2@"]
	if !ok {
		t.Fatalf("media = %+v, want @M2@ imported", media)
	}
	if wantTitle := strings.Repeat("é", 499) + "…"; m.Title != wantTitle {
		t.Errorf("@M2@ title = %q, want %q", m.Title, wantTitle)
	}
	if wantDesc := long + "\n\nA record note."; m.Description != wantDesc {
		t.Errorf("@M2@ description = %q, want %q", m.Description, wantDesc)
	}
	if len(m.Files) != 1 || m.Files[0].Path != "b.jpg" {
		t.Errorf("@M2@ files = %+v, want b.jpg", m.Files)
	}
	item := domain.NewMedia(m.Title, m.EntityType, m.EntityID)
	item.Description = m.Description
	if err := item.Validate(); err != nil {
		t.Errorf("@M2@ as stored fails validation: %v", err)
	}
}

// A link's over-long TITL, which replaces the record's for that owner, is
// shortened the same way, ahead of the link's own note (#1761).
func TestImportGedcom_MediaLinkTitleOverLimitIsShortened(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)

	long := strings.Repeat("x", 600)
	ged := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n2 TITL Short\n" +
		"0 @I1@ INDI\n1 NAME A /B/\n1 OBJE @M1@\n2 TITL " + long + "\n2 NOTE Link note.\n0 TRLR\n"
	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.MediaImported != 1 {
		t.Fatalf("MediaImported = %d, want 1 (warnings %q)", result.MediaImported, result.Warnings)
	}
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	media, _, err := readStore.ListMediaForEntity(ctx, "person", persons[0].ID, repository.DefaultListOptions())
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	if got, want := media[0].Title, strings.Repeat("x", 499)+"…"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got, want := media[0].Description, long+"\n\nLink note."; got != want {
		t.Errorf("description = %q, want %q", got, want)
	}
}

// linkDetailGedcom links @M1@ from John with a crop, a title and a note, and
// from Mary with none; Will's inline link has its own (#1584). @M1@ is not an
// image, so John's crop is his item's, not a photo tag (ADR-015 §3).
const linkDetailGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE scans/reunion.pdf
2 FORM application/pdf
2 TITL Reunion
1 NOTE Taken at the 1910 reunion.
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 CROP
3 TOP 10
3 LEFT 20
3 HEIGHT 100
3 WIDTH 80
2 TITL John at the reunion
2 NOTE Second from the left.
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @M1@
0 @I3@ INDI
1 NAME Will /Doe/
1 OBJE
2 FILE photos/will.jpg
3 FORM image/jpeg
2 TITL Will at twenty
2 CROP
3 TOP 5
3 LEFT 6
2 NOTE On the farm.
0 TRLR
`

// personMedia returns the one media item of the person named given.
func personMedia(t *testing.T, ctx context.Context, readStore repository.ReadModelStore, given string) repository.MediaReadModel {
	t.Helper()
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	for _, p := range persons {
		if p.GivenName == given {
			media, _, err := readStore.ListMediaForEntity(ctx, "person", p.ID, repository.DefaultListOptions())
			if err != nil || len(media) != 1 {
				t.Fatalf("%s media = %+v, %v; want one item", given, media, err)
			}
			return media[0]
		}
	}
	t.Fatalf("no person named %s", given)
	return repository.MediaReadModel{}
}

func cropOf(m repository.MediaReadModel) [4]*int {
	return [4]*int{m.CropTop, m.CropLeft, m.CropHeight, m.CropWidth}
}

func wantCrop(t *testing.T, name string, m repository.MediaReadModel, want [4]*int) {
	t.Helper()
	got := cropOf(m)
	for i, field := range []string{"top", "left", "height", "width"} {
		if (got[i] == nil) != (want[i] == nil) || (got[i] != nil && *got[i] != *want[i]) {
			t.Errorf("%s crop %s = %v, want %v", name, field, deref(got[i]), deref(want[i]))
		}
	}
}

func deref(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

// A link's CROP, TITL and NOTE reach only the item of the owner whose link
// carries them, for pointer and inline links alike (#1584).
func TestImportGedcom_MediaLinkTitleNotesAndCrop(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(linkDetailGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}

	john := personMedia(t, ctx, readStore, "John")
	if john.Title != "John at the reunion" || john.Description != "Taken at the 1910 reunion.\n\nSecond from the left." {
		t.Errorf("John's item = title %q, description %q; want the link's title and both notes", john.Title, john.Description)
	}
	wantCrop(t, "John's item", john, [4]*int{new(10), new(20), new(100), new(80)})

	mary := personMedia(t, ctx, readStore, "Mary")
	if mary.Title != "Reunion" || mary.Description != "Taken at the 1910 reunion." {
		t.Errorf("Mary's item = title %q, description %q; want the file's title and the record's note", mary.Title, mary.Description)
	}
	wantCrop(t, "Mary's item", mary, [4]*int{})

	will := personMedia(t, ctx, readStore, "Will")
	if will.Title != "Will at twenty" || will.Description != "On the farm." {
		t.Errorf("Will's item = title %q, description %q; want the inline link's title and note", will.Title, will.Description)
	}
	wantCrop(t, "Will's item", will, [4]*int{new(5), new(6), nil, nil})
}

// Export writes the link detail of an imported group's items on their links,
// so a re-import gives every item back its title, description and crop and
// keeps John's and Mary's items one group (#1478, #1584).
func TestImportGedcom_MediaLinkDetailRoundTripKeepsTheGroup(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(linkDetailGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	out := exportGedcom(t, readStore)
	if n := strings.Count(out, " OBJE\n"); n != 2 {
		t.Errorf("export writes %d OBJE records, want 2 (the shared one and Will's):\n%s", n, out)
	}

	again := memory.NewReadModelStore()
	if _, err := command.NewHandler(memory.NewEventStore(), again).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(out)}); err != nil {
		t.Fatalf("re-import: %v", err)
	}
	for _, given := range []string{"John", "Mary", "Will"} {
		before, after := personMedia(t, ctx, readStore, given), personMedia(t, ctx, again, given)
		if after.Title != before.Title || after.Description != before.Description {
			t.Errorf("%s's item = title %q, description %q; want %q, %q", given, after.Title, after.Description, before.Title, before.Description)
		}
		wantCrop(t, given+"'s re-imported item", after, cropOf(before))
	}
	john, mary := personMedia(t, ctx, again, "John"), personMedia(t, ctx, again, "Mary")
	if john.GroupID == nil || mary.GroupID == nil || *john.GroupID != *mary.GroupID {
		t.Errorf("re-imported groups John %v, Mary %v; want one group", john.GroupID, mary.GroupID)
	}
}

// sharedNoteMediaGedcom links @M1@, whose record points to shared note @N1@,
// from John with a link pointing to @N2@ and from Mary with a plain link, in
// GEDCOM 7.0 (SNOTE) and 5.5.1 (NOTE) form (#1756).
var sharedNoteMediaGedcom = map[string]string{
	"7.0": `0 HEAD
1 GEDC
2 VERS 7.0
0 @N1@ SNOTE Taken at the 1910 reunion.
0 @N2@ SNOTE Second from the left.
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
2 TITL Reunion
1 SNOTE @N1@
1 NOTE Scanned in 2001.
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 SNOTE @N2@
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @M1@
0 TRLR
`,
	"5.5.1": `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @N1@ NOTE Taken at the 1910 reunion.
0 @N2@ NOTE Second from the left.
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM jpg
2 TITL Reunion
1 NOTE @N1@
1 NOTE Scanned in 2001.
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 NOTE @N2@
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @M1@
0 TRLR
`,
}

// A shared note an OBJE record or link points to gives its text to the
// description of every owner's item, or of the linking owner's only, and
// export and re-import keep it (#1756).
func TestImportGedcom_MediaSharedNotes(t *testing.T) {
	const (
		wantJohn = "Taken at the 1910 reunion.\n\nScanned in 2001.\n\nSecond from the left."
		wantMary = "Taken at the 1910 reunion.\n\nScanned in 2001."
	)
	for version, ged := range sharedNoteMediaGedcom {
		t.Run(version, func(t *testing.T) {
			ctx := context.Background()
			readStore := memory.NewReadModelStore()
			result, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)})
			if err != nil {
				t.Fatalf("ImportGedcom: %v", err)
			}
			if slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "points to no note") }) {
				t.Errorf("warnings %q report a note record as missing", result.Warnings)
			}
			// The notes are in the descriptions, so none is reported lost (#1773).
			if slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "not imported") }) {
				t.Errorf("warnings %q report an imported note as not imported", result.Warnings)
			}
			if got := personMedia(t, ctx, readStore, "John").Description; got != wantJohn {
				t.Errorf("John's description = %q, want %q", got, wantJohn)
			}
			if got := personMedia(t, ctx, readStore, "Mary").Description; got != wantMary {
				t.Errorf("Mary's description = %q, want %q", got, wantMary)
			}

			again := memory.NewReadModelStore()
			if _, err := command.NewHandler(memory.NewEventStore(), again).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(exportGedcom(t, readStore))}); err != nil {
				t.Fatalf("re-import: %v", err)
			}
			if got := personMedia(t, ctx, again, "John").Description; got != wantJohn {
				t.Errorf("re-imported John's description = %q, want %q", got, wantJohn)
			}
			if got := personMedia(t, ctx, again, "Mary").Description; got != wantMary {
				t.Errorf("re-imported Mary's description = %q, want %q", got, wantMary)
			}
		})
	}
}

// Each shared note a media record or link points to is exported with its text
// once, in its note record, and the inline text once; the items read back the
// same, and a second export gives the same media (#1901).
func TestExportGedcom_MediaSharedNoteTextOnce(t *testing.T) {
	longTitle := strings.TrimSpace(strings.Repeat("Long title. ", 60))
	records := "0 @N1@ SNOTE Taken at the 1910 reunion.\n1 CONT\n1 CONT On the farm.\n" +
		"0 @N2@ SNOTE Second from the left.\n" +
		"0 @N3@ SNOTE Only on a photo.\n" +
		"0 @N4@ SNOTE Kept private.\n1 _RESN confidential\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n1 SNOTE @N1@\n1 NOTE Scanned in 2001.\n" +
		"0 @M2@ OBJE\n1 FILE b.jpg\n2 FORM image/jpeg\n2 TITL " + longTitle + "\n1 SNOTE @N3@\n1 SNOTE @N4@\n1 NOTE Faded.\n" +
		"0 @I1@ INDI\n1 NAME John /Doe/\n1 OBJE @M1@\n2 SNOTE @N2@\n2 NOTE Wearing a hat.\n" +
		"0 @I2@ INDI\n1 NAME Mary /Roe/\n1 OBJE @M1@\n" +
		"0 @I3@ INDI\n1 NAME Will /Poe/\n1 OBJE @M2@\n0 TRLR\n"
	html := strings.Replace(records, "SNOTE Second from the left.\n", "SNOTE <p>Second <b>from</b> the left.</p>\n1 MIME text/html\n", 1)
	head70, head551 := "0 HEAD\n1 GEDC\n2 VERS 7.0\n", "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n"

	texts := []string{"Taken at the 1910 reunion.", "On the farm.", "Second from the left.", "Only on a photo.",
		"Kept private.", "Scanned in 2001.", "Wearing a hat.", "Faded."}
	htmlTexts := slices.Replace(slices.Clone(texts), 2, 3, "<p>Second <b>from</b> the left.</p>")

	tests := []struct {
		name   string
		ged    string
		target gedcomgo.Version
		texts  []string
	}{
		{"5.5.1 file, default version", head551 + strings.ReplaceAll(records, "SNOTE", "NOTE"), "", texts},
		{"5.5.1 file, as 5.5.1", head551 + strings.ReplaceAll(records, "SNOTE", "NOTE"), gedcomgo.Version551, texts},
		{"5.5.1 file, as 7.0", head551 + strings.ReplaceAll(records, "SNOTE", "NOTE"), gedcomgo.Version70, texts},
		{"7.0 file, as 5.5", head70 + records, gedcomgo.Version55, texts},
		{"7.0 file, as 7.0", head70 + records, gedcomgo.Version70, texts},
		{"HTML note, default version", head70 + html, "", htmlTexts},
		// 5.5.1 keeps no MIME, so the note's plain text stays on the link.
		{"HTML note, as 5.5.1", head70 + html, gedcomgo.Version551, append(slices.Clone(htmlTexts), "Second from the left.")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			importAndExport := func(ged string) (map[string]string, string) {
				t.Helper()
				rs := memory.NewReadModelStore()
				if _, err := command.NewHandler(memory.NewEventStore(), rs).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)}); err != nil {
					t.Fatalf("ImportGedcom: %v", err)
				}
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: tt.target}); err != nil {
					t.Fatalf("export: %v", err)
				}
				descriptions := make(map[string]string)
				for _, given := range []string{"John", "Mary", "Will"} {
					descriptions[given] = personMedia(t, ctx, rs, given).Description
				}
				return descriptions, buf.String()
			}

			const record = "Taken at the 1910 reunion.\n\nOn the farm.\n\nScanned in 2001."
			want := map[string]string{
				"John": record + "\n\nSecond from the left.\n\nWearing a hat.",
				"Mary": record,
				"Will": longTitle + "\n\nOnly on a photo.\n\nFaded.",
			}
			first, out := importAndExport(tt.ged)
			second, outAgain := importAndExport(out)
			if !maps.Equal(first, want) {
				t.Errorf("descriptions = %q, want %q", first, want)
			}
			if !maps.Equal(second, want) {
				t.Errorf("re-imported descriptions = %q, want %q", second, want)
			}
			for _, exported := range []string{out, outAgain} {
				for _, text := range tt.texts {
					if n := strings.Count(exported, text); n != 1 {
						t.Errorf("%q is in the export %d times, want once:\n%s", text, n, exported)
					}
				}
			}
		})
	}
}

// A note under an OBJE link the import does not keep (a second link from the
// same owner, even with the first's note, a link to no OBJE record, an inline
// link with no file, a link in a submitter record) is still reported as not
// imported; the notes of the links it keeps are not, escaped "@@", padded
// pointer and CONT lines included (#1773).
func TestImportGedcom_MediaDroppedLinkNotesWarn(t *testing.T) {
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM jpg\n" +
		"0 @I1@ INDI\n1 NAME John /Doe/\n" +
		"1 OBJE @M1@\n2 NOTE First link.\n" +
		"1 BIRT\n2 OBJE @M1@\n3 NOTE Second link.\n" +
		"1 DEAT\n2 OBJE @M1@\n3 NOTE First link.\n" +
		"1 OBJE\n2 FILE b.jpg\n3 FORM jpg\n2 NOTE Inline with a file.\n3 CONT Second line.\n" +
		"1 OBJE\n2 FORM jpg\n2 NOTE Inline with no file.\n" +
		"1 OBJE @M2@\n2 NOTE Write to jo@@example.com\n2 NOTE  @N1@\n" +
		"1 OBJE @M9@\n2 NOTE No such record.\n" +
		"0 @M2@ OBJE\n1 FILE c.jpg\n2 FORM jpg\n" +
		"0 @N1@ NOTE Shared.\n" +
		"0 @U1@ SUBM\n1 NAME Ann Smith\n1 OBJE @M1@\n2 NOTE Submitter link.\n0 TRLR\n"
	result, err := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore()).ImportGedcom(context.Background(), command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	var got []string
	for _, w := range result.Warnings {
		if strings.Contains(w, "not imported") {
			got = append(got, w)
		}
	}
	want := []string{
		`Individual @I1@: NOTE under BIRT.OBJE not imported: "Second link."`,
		`Individual @I1@: NOTE under DEAT.OBJE not imported: "First link."`,
		`Individual @I1@: NOTE under OBJE not imported: "Inline with no file."`,
		`Individual @I1@: NOTE under OBJE not imported: "No such record."`,
		`Submitter @U1@: NOTE under OBJE not imported: "Submitter link."`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("not-imported warnings =\n%q\nwant\n%q", got, want)
	}
}

// A media note pointer to no note record is left out of the description with
// a warning naming where it is (#1756).
func TestImportGedcom_MediaNotePointerToNoRecordWarns(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	ged := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n1 SNOTE @N8@\n1 NOTE Kept.\n" +
		"0 @I1@ INDI\n1 NAME John /Doe/\n1 OBJE @M1@\n2 SNOTE @N9@\n0 TRLR\n"
	result, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	for _, want := range []string{
		"Media @M1@: OBJE note @N8@ points to no note record; not imported",
		"Individual @I1@: OBJE note @N9@ points to no note record; not imported",
	} {
		if !slices.Contains(result.Warnings, want) {
			t.Errorf("warnings %q lack %q", result.Warnings, want)
		}
	}
	if got := personMedia(t, ctx, readStore, "John").Description; got != "Kept." {
		t.Errorf("John's description = %q, want %q", got, "Kept.")
	}
}

// A shared note both the OBJE record and the owner's link point to, or the
// record twice, appears once in the item's description (#1774).
func TestImportGedcom_MediaSharedNoteGivenOnce(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	ged := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @N1@ SNOTE Taken at the 1910 reunion.\n0 @N2@ SNOTE Second from the left.\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n1 SNOTE @N1@\n1 SNOTE @N1@\n" +
		"0 @I1@ INDI\n1 NAME John /Doe/\n1 OBJE @M1@\n2 SNOTE @N1@\n2 SNOTE @N2@\n2 SNOTE @N2@\n0 TRLR\n"
	if _, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if got, want := personMedia(t, ctx, readStore, "John").Description, "Taken at the 1910 reunion.\n\nSecond from the left."; got != want {
		t.Errorf("John's description = %q, want %q", got, want)
	}
}

// An HTML shared note (MIME text/html) an OBJE record or link points to gives
// the plain-text description its text without markup (#1774).
func TestImportGedcom_MediaHTMLSharedNoteText(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	ged := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @N1@ SNOTE <p>Taken at the <b>1910</b> reunion &amp; picnic.</p><p>Scanned in 2001.</p>\n1 MIME text/html\n" +
		"0 @N2@ SNOTE Second <i>from</i> the left.<br>Wearing a hat.\n1 MIME text/html\n" +
		"0 @N3@ SNOTE Plain <b>text</b> stays as written.\n1 MIME text/plain\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n1 SNOTE @N1@\n1 SNOTE @N3@\n" +
		"0 @I1@ INDI\n1 NAME John /Doe/\n1 OBJE @M1@\n2 SNOTE @N2@\n0 TRLR\n"
	if _, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	want := "Taken at the 1910 reunion & picnic.\nScanned in 2001.\n\n" +
		"Plain <b>text</b> stays as written.\n\n" +
		"Second from the left.\nWearing a hat."
	if got := personMedia(t, ctx, readStore, "John").Description; got != want {
		t.Errorf("John's description = %q, want %q", got, want)
	}
}

// A private shared note an OBJE record or link points to keeps its text out
// of the media description, which carries no note restriction, with a
// warning; the note itself is still imported, private (#1756).
func TestImportGedcom_MediaPrivateSharedNoteLeftOut(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	ged := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @N1@ SNOTE Adopted.\n1 _RESN confidential\n" +
		"0 @N2@ SNOTE Birth mother named.\n1 RESN PRIVACY\n" +
		"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n1 SNOTE @N1@\n1 NOTE Kept.\n" +
		"0 @I1@ INDI\n1 NAME John /Doe/\n1 OBJE @M1@\n2 SNOTE @N2@\n0 TRLR\n"
	result, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	for _, want := range []string{
		"Media @M1@: OBJE note @N1@ is private; its text is left out of the media description",
		"Individual @I1@: OBJE note @N2@ is private; its text is left out of the media description",
	} {
		if !slices.Contains(result.Warnings, want) {
			t.Errorf("warnings %q lack %q", result.Warnings, want)
		}
	}
	if got := personMedia(t, ctx, readStore, "John").Description; got != "Kept." {
		t.Errorf("John's description = %q, want %q", got, "Kept.")
	}
	notes, _, err := readStore.ListNotes(ctx, repository.DefaultListOptions())
	if err != nil || len(notes) != 2 {
		t.Fatalf("notes = %d, %v; want 2", len(notes), err)
	}
	for _, n := range notes {
		if !n.Restriction.IsPrivate() {
			t.Errorf("note %q restriction = %q, want private", n.Text, n.Restriction)
		}
	}
}

// The crop is part of the imported version 1, so a rollback to it restores
// a crop an editor cleared (#1584).
func TestRollbackMedia_ToImportedVersionRestoresTheCrop(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(linkDetailGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	john := personMedia(t, ctx, readStore, "John")
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: john.ID, Version: john.Version,
		CropTop: command.Clear[int](), CropLeft: command.Set(1), CropHeight: command.Clear[int](), CropWidth: command.Clear[int](),
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	wantCrop(t, "edited item", personMedia(t, ctx, readStore, "John"), [4]*int{nil, new(1), nil, nil})

	if _, err := handler.RollbackMedia(ctx, john.ID, 1); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	wantCrop(t, "rolled back item", personMedia(t, ctx, readStore, "John"), [4]*int{new(10), new(20), new(100), new(80)})
}

// A rollback whose group mark fails to append on another item stores nothing,
// the rolled back item included (ADR-014).
func TestRollbackMedia_FailedGroupMarkWritesNothing(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	failing := failingStreamOnce{memory.NewEventStore(), new(uuid.UUID)}
	handler := command.NewHandler(failing, readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(mediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	group := groupMedia(t, ctx, readStore)
	target := group[0]
	public := false
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: target.ID, Private: &public, Version: target.Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	*failing.streamID = group[1].ID
	before, _ := failing.ReadAll(ctx, 0, 10000)

	if _, err := handler.RollbackMedia(ctx, target.ID, 1); err == nil {
		t.Fatal("RollbackMedia succeeded, want the failed append of the other item")
	}
	if after, _ := failing.ReadAll(ctx, 0, 10000); len(after) != len(before) {
		t.Errorf("event log grew from %d to %d events, want none from the failed rollback", len(before), len(after))
	}
	for _, m := range groupMedia(t, ctx, readStore) {
		if m.Restriction.IsPrivate() {
			t.Errorf("item of %s has restriction %q, want none private after the failed rollback", m.EntityType, m.Restriction)
		}
	}
}

// Ancestry's export names each media item without carrying its file. The import
// keeps what it says of the item on every copy: the object ID, the declared
// size and dimensions, and the date; and reads its TYPE image as a photo (#1569).
func TestImportGedcom_AncestryMediaDetails(t *testing.T) {
	ctx := context.Background()
	file, err := os.Open("../../testdata/gedcom-5.5/ancestry-media-sample.ged")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "a.ged", Reader: file}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	items, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("ListAllMedia: %v", err)
	}

	type details struct {
		oid           string
		size          int64
		width, height int
		date          string
	}
	want := map[string]details{
		"IMG_0001.PNG": {"11111111-2222-4333-8444-555555555501", 423904, 1242, 2208, "22 Jun 2018"},
		"IMG_0002.JPG": {"11111111-2222-4333-8444-555555555502", 476571, 1784, 2048, "3 Mar 2018"},
		"register.jpg": {"11111111-2222-4333-8444-555555555503", 865099, 3000, 2000, ""},
	}
	copies := map[string]int{}
	for _, m := range items {
		copies[m.Title]++
		if len(m.ExternalIDs) != 1 || len(m.Files) != 1 {
			t.Fatalf("%s: external IDs = %+v, files = %+v, want one of each", m.Title, m.ExternalIDs, m.Files)
		}
		if m.ExternalIDs[0].Type != domain.AncestryOIDType {
			t.Errorf("%s: external ID type = %q, want %q", m.Title, m.ExternalIDs[0].Type, domain.AncestryOIDType)
		}
		f := m.Files[0]
		if got := (details{m.ExternalIDs[0].Value, f.DeclaredSize, f.DeclaredWidth, f.DeclaredHeight, m.DateRaw}); got != want[m.Title] {
			t.Errorf("%s = %+v, want %+v", m.Title, got, want[m.Title])
		}
		if m.MediaType != domain.MediaPhoto {
			t.Errorf("%s: media type = %q, want photo", m.Title, m.MediaType)
		}
		if m.FileSize != 0 || m.HasContent {
			t.Errorf("%s: file size = %d, has content = %v, want no content", m.Title, m.FileSize, m.HasContent)
		}
	}
	// @O1@ is linked from a person and a family.
	if want := map[string]int{"IMG_0001.PNG": 2, "IMG_0002.JPG": 1, "register.jpg": 1}; !maps.Equal(copies, want) {
		t.Errorf("items by title = %v, want %v", copies, want)
	}
}
