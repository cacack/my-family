package gedcom_test

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// taggedPhotoStore holds Ann's photo, in which Ann, Ben and Cal are tagged,
// with a box naming no one and one naming Dan, whom the store redacts
// (ADR-015). Ann's own link comes first, so a person can be tagged in a photo
// they own.
func taggedPhotoStore(t *testing.T) *memory.ReadModelStore {
	t.Helper()
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	ids := map[string]uuid.UUID{}
	for i, given := range []string{"Ann", "Ben", "Cal", "Dan"} {
		p := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I" + string(rune('1'+i)) + "@", GivenName: given, Surname: "Lee", Version: 1, UpdatedAt: now}
		if err := rs.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatalf("SavePerson: %v", err)
		}
		ids[given] = p.ID
	}
	photo := &repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: ids["Ann"], Title: "Reunion", MediaType: domain.MediaPhoto,
		Files:   []domain.MediaFile{{Path: "photos/reunion.jpg", Format: "image/jpeg"}},
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := rs.SaveMedia(ctx, domain.MainBranchID, photo); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	tag := func(person *uuid.UUID, left, top int, width, height *int) {
		if err := rs.SaveMediaTag(ctx, domain.MainBranchID, &repository.MediaTagReadModel{
			ID: uuid.New(), MediaID: photo.ID, PersonID: person, Left: left, Top: top, Width: width, Height: height,
			Version: 1, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("SaveMediaTag: %v", err)
		}
	}
	ann, ben, cal := ids["Ann"], ids["Ben"], ids["Cal"]
	tag(&ben, 120, 40, new(60), new(80))
	tag(&ann, 10, 20, new(50), new(70))
	tag(&cal, 230, 35, nil, nil)
	tag(nil, 300, 30, new(40), new(40))
	return rs
}

// redactingStore marks the tags naming person as redacted, as
// query.PrivacyStore does for a protected person.
type redactingStore struct {
	*memory.ReadModelStore
	person uuid.UUID
}

func (s redactingStore) ListMediaTagsForMedia(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	tags, err := s.ReadModelStore.ListMediaTagsForMedia(ctx, branchID, mediaID)
	for i := range tags {
		if tags[i].PersonID != nil && *tags[i].PersonID == s.person {
			tags[i].Redacted = true
		}
	}
	return tags, err
}

// personID returns the ID of the person named given in rs.
func personID(t *testing.T, rs repository.ReadModelStore, given string) uuid.UUID {
	t.Helper()
	persons, _, err := rs.ListPersons(context.Background(), repository.DefaultListOptions())
	if err != nil {
		t.Fatalf("ListPersons: %v", err)
	}
	for _, p := range persons {
		if p.GivenName == given {
			return p.ID
		}
	}
	t.Fatalf("no person named %s", given)
	return uuid.Nil
}

// A 7.0 export writes the photo once, linked from each tagged person with
// that person's box as CROP, after any link the person has to it already; a
// box naming no one, or a person not exported, is left out and counted
// (ADR-015 §3).
func TestExport_PhotoTagsAsCroppedLinks(t *testing.T) {
	ctx := context.Background()
	rs := taggedPhotoStore(t)
	dan := personID(t, rs, "Dan")
	if err := rs.SaveMediaTag(ctx, domain.MainBranchID, &repository.MediaTagReadModel{
		ID: uuid.New(), MediaID: mustOneMedia(t, rs).ID, PersonID: &dan, Left: 1, Top: 1, Version: 1,
	}); err != nil {
		t.Fatalf("SaveMediaTag: %v", err)
	}

	var buf bytes.Buffer
	result, err := gedcom.NewExporter(redactingStore{rs, dan}).Export(ctx, &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.Version != gedcomgo.Version70 {
		t.Errorf("version = %s, want 7.0 for the CROPs", result.Version)
	}
	if n := strings.Count(out, " OBJE\n"); n != 1 || result.MediaExported != 1 {
		t.Errorf("export writes %d OBJE records (MediaExported %d), want one:\n%s", n, result.MediaExported, out)
	}
	for xref, want := range map[string]string{
		"0 @I1@ INDI": "1 OBJE @O1@\n1 OBJE @O1@\n2 CROP\n3 TOP 20\n3 LEFT 10\n3 HEIGHT 70\n3 WIDTH 50\n",
		"0 @I2@ INDI": "1 OBJE @O1@\n2 CROP\n3 TOP 40\n3 LEFT 120\n3 HEIGHT 80\n3 WIDTH 60\n",
		"0 @I3@ INDI": "1 OBJE @O1@\n2 CROP\n3 TOP 35\n3 LEFT 230\n",
	} {
		if indi := strings.Join(recordOf(out, xref), "\n") + "\n"; !strings.Contains(indi, want) {
			t.Errorf("%s =\n%s\nwant the links\n%s", xref, indi, want)
		}
	}
	if indi := strings.Join(recordOf(out, "0 @I4@ INDI"), "\n"); strings.Contains(indi, "OBJE") {
		t.Errorf("Dan's record links the photo, want his redacted tag left out:\n%s", indi)
	}
	for _, want := range []string{"1 photo tag naming no one left out", "1 photo tag left out: the tagged person is not exported"} {
		if !slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.HasPrefix(w, want) }) {
			t.Errorf("warnings %q lack %q", result.Warnings, want)
		}
	}
	if len(result.DataLoss) != 0 {
		t.Errorf("data loss = %+v, want none at 7.0", result.DataLoss)
	}
}

// mustOneMedia returns the one media item in rs.
func mustOneMedia(t *testing.T, rs repository.ReadModelStore) repository.MediaReadModel {
	t.Helper()
	media, err := rs.ListAllMedia(context.Background(), domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	return media[0]
}

// A 5.5.1 export, which has no CROP, still links the photo from each tagged
// person and says in its report how many boxes it left out (ADR-015 §3).
func TestExport_PhotoTagsIn551LeaveOutTheBoxes(t *testing.T) {
	var buf bytes.Buffer
	result, err := gedcom.NewExporter(taggedPhotoStore(t)).ExportWithOptions(context.Background(), &buf, gedcom.ExportOptions{TargetVersion: gedcomgo.Version551})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.Version != gedcomgo.Version551 || strings.Contains(out, "CROP") {
		t.Errorf("version %s with CROP %t, want 5.5.1 and no CROP", result.Version, strings.Contains(out, "CROP"))
	}
	for _, xref := range []string{"0 @I2@ INDI", "0 @I3@ INDI"} {
		if !slices.Contains(recordOf(out, xref), "1 OBJE @O1@") {
			t.Errorf("%s = %q, want a link to the photo", xref, recordOf(out, xref))
		}
	}
	if n := strings.Count(strings.Join(recordOf(out, "0 @I1@ INDI"), "\n"), "1 OBJE @O1@"); n != 2 {
		t.Errorf("Ann links the photo %d times, want 2: as its owner and as tagged", n)
	}
	want := gedcom.DataLossDetail{
		Feature: "Photo tag boxes (CROP)",
		Reason:  "GEDCOM 5.5.1 has no CROP: 3 boxes left out; each tagged person still links the photo",
	}
	if !slices.ContainsFunc(result.DataLoss, func(d gedcom.DataLossDetail) bool { return reflect.DeepEqual(d, want) }) || result.SourceVersion != gedcomgo.Version70 {
		t.Errorf("data loss %+v, source version %s; want %+v from 7.0", result.DataLoss, result.SourceVersion, want)
	}
}

// photoLinksGedcom is a 7.0 file whose @I1@..@I3@ and @F1@ link one OBJE
// record @M1@ with the links given (each after "1 OBJE @M1@" under its
// record, "" for none); file and form are @M1@'s FILE and FORM.
func photoLinksGedcom(file, form string, links map[string][]string) string {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @M1@ OBJE\n1 FILE " + file + "\n2 FORM " + form + "\n")
	for _, rec := range []string{"@I1@ INDI\n1 NAME Ann /Lee/", "@I2@ INDI\n1 NAME Ben /Lee/", "@I3@ INDI\n1 NAME Cal /Lee/", "@F1@ FAM\n1 HUSB @I1@"} {
		b.WriteString("0 " + rec + "\n")
		for _, link := range links[rec[:4]] {
			b.WriteString("1 OBJE @M1@\n" + link)
		}
	}
	b.WriteString("0 TRLR\n")
	return b.String()
}

const (
	cropA = "2 CROP\n3 TOP 1\n3 LEFT 2\n3 HEIGHT 3\n3 WIDTH 4\n"
	cropB = "2 CROP\n3 TOP 5\n3 LEFT 6\n"
)

// Each row of ADR-015 §3's import table: which links to one OBJE record make
// its items' owners, which make tags, and the crops each keeps.
func TestImport_PhotoLinksAsTags(t *testing.T) {
	type owner struct {
		xref string
		crop bool
	}
	type tag struct {
		xref          string
		left, top     int
		width, height *int
	}
	tagA := func(xref string) tag { return tag{xref, 2, 1, new(4), new(3)} }
	tagB := func(xref string) tag { return tag{xref, 6, 5, nil, nil} }
	tests := []struct {
		name       string
		file, form string
		links      map[string][]string
		wantOwners []owner
		wantTags   []tag
	}{
		{"one link with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropA}},
			[]owner{{"@I1@", true}}, nil},
		{"several, none with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {""}, "@I2@": {""}},
			[]owner{{"@I1@", false}, {"@I2@", false}}, nil},
		{"several, some person links with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropA}, "@I2@": {""}, "@I3@": {cropB}},
			[]owner{{"@I2@", false}}, []tag{tagA("@I1@"), tagB("@I3@")}},
		{"several, every link a person link with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropA}, "@I2@": {cropB}, "@I3@": {cropA}},
			[]owner{{"@I1@", false}}, []tag{tagA("@I1@"), tagB("@I2@"), tagA("@I3@")}},
		{"a family link with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropB}, "@F1@": {cropA}},
			[]owner{{"@F1@", true}}, []tag{tagB("@I1@")}},
		{"one person, several links with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropA, cropB}, "@I2@": {""}},
			[]owner{{"@I2@", false}}, []tag{tagA("@I1@"), tagB("@I1@")}},
		{"one record, its first link with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropA, ""}},
			[]owner{{"@I1@", true}}, nil},
		{"one record, several links with a crop", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {cropA, cropB}},
			[]owner{{"@I1@", true}}, []tag{tagB("@I1@")}},
		{"an owner tagged in its own photo", "photos/reunion.jpg", "image/jpeg", map[string][]string{"@I1@": {"", cropA}},
			[]owner{{"@I1@", false}}, []tag{tagA("@I1@")}},
		{"a bare image FORM", "photos/reunion", "jpg", map[string][]string{"@I1@": {cropA}, "@I2@": {""}},
			[]owner{{"@I2@", false}}, []tag{tagA("@I1@")}},
		{"a FORM that is no format", "photos/reunion.jpg", "photo", map[string][]string{"@I1@": {""}, "@I2@": {cropA}},
			[]owner{{"@I1@", false}}, []tag{tagA("@I2@")}},
		{"a FORM that is no format on a document", "scans/reunion.pdf", "photo", map[string][]string{"@I1@": {""}, "@I2@": {cropA}},
			[]owner{{"@I1@", false}, {"@I2@", true}}, nil},
		{"a bare non-image FORM", "photos/reunion.jpg", "pdf", map[string][]string{"@I1@": {""}, "@I2@": {cropA}},
			[]owner{{"@I1@", false}, {"@I2@", true}}, nil},
		{"not an image", "scans/reunion.pdf", "application/pdf", map[string][]string{"@I1@": {cropA}, "@I2@": {""}},
			[]owner{{"@I1@", true}, {"@I2@", false}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(photoLinksGedcom(tt.file, tt.form, tt.links)))
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if len(media) != 1 {
				t.Fatalf("media = %+v, want one record", media)
			}
			xrefOf := map[uuid.UUID]string{result.FamilyXrefToID["@F1@"]: "@F1@"}
			for xref, id := range result.PersonXrefToID {
				xrefOf[id] = xref
			}
			var owners []owner
			for _, o := range media[0].Owners {
				owners = append(owners, owner{xrefOf[o.EntityID], o.CropLeft != nil})
			}
			if !reflect.DeepEqual(owners, tt.wantOwners) {
				t.Errorf("owners = %+v, want %+v", owners, tt.wantOwners)
			}
			var tags []tag
			for _, tg := range media[0].Tags {
				tags = append(tags, tag{xrefOf[tg.PersonID], tg.Left, tg.Top, tg.Width, tg.Height})
			}
			if !reflect.DeepEqual(tags, tt.wantTags) {
				t.Errorf("tags = %+v, want %+v", tags, tt.wantTags)
			}
		})
	}
}

// An owner tagged in their own photo first placed under an event is linked
// there, after the place's link, so re-import does not read the tag box as
// the photo's crop; when that event is not written, both links go to the
// record, the place's first, and the tag is kept (#2030).
func TestExport_OwnerTagUnderFirstPlace(t *testing.T) {
	gone := uuid.New()
	for name, tc := range map[string]struct {
		place func(person uuid.UUID) (domain.FactType, *uuid.UUID)
		want  string
	}{
		"birth": {
			place: func(person uuid.UUID) (domain.FactType, *uuid.UUID) { return domain.FactPersonBirth, &person },
			want:  "1 BIRT\n2 OBJE @O1@\n2 OBJE @O1@\n3 CROP\n4 TOP 20\n4 LEFT 10\n4 HEIGHT 70\n4 WIDTH 50\n",
		},
		"deleted event": {
			place: func(uuid.UUID) (domain.FactType, *uuid.UUID) { return domain.FactPersonBurial, &gone },
			want:  "1 OBJE @O1@\n1 OBJE @O1@\n2 CROP\n3 TOP 20\n3 LEFT 10\n3 HEIGHT 70\n3 WIDTH 50\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			rs := memory.NewReadModelStore()
			now := time.Now()
			ann := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
			if err := rs.SavePerson(ctx, domain.MainBranchID, ann); err != nil {
				t.Fatalf("SavePerson: %v", err)
			}
			factType, factID := tc.place(ann.ID)
			photo := &repository.MediaReadModel{
				ID: uuid.New(), EntityType: "person", EntityID: ann.ID, Title: "Portrait", MediaType: domain.MediaPhoto,
				FactType: factType, FactID: factID,
				Files:   []domain.MediaFile{{Path: "photos/portrait.jpg", Format: "image/jpeg"}},
				Version: 1, CreatedAt: now, UpdatedAt: now,
			}
			if err := rs.SaveMedia(ctx, domain.MainBranchID, photo); err != nil {
				t.Fatalf("SaveMedia: %v", err)
			}
			if err := rs.SaveMediaTag(ctx, domain.MainBranchID, &repository.MediaTagReadModel{
				ID: uuid.New(), MediaID: photo.ID, PersonID: &ann.ID, Left: 10, Top: 20, Width: new(50), Height: new(70),
				Version: 1, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				t.Fatalf("SaveMediaTag: %v", err)
			}

			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
				t.Fatalf("export: %v", err)
			}
			indi := strings.Join(recordOf(buf.String(), "0 @I1@ INDI"), "\n") + "\n"
			if !strings.Contains(indi, tc.want) || strings.Count(indi, "OBJE @O1@") != 2 {
				t.Errorf("Ann's record =\n%s\nwant exactly the links\n%s", indi, tc.want)
			}
		})
	}
}
