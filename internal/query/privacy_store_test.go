package query_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// privacyTree is a small tree with a dead person, a private (dead) person and
// two living people, saved straight into a memory store, and the privacy
// decorator over it (ADR-008 §5).
type privacyTree struct {
	raw   *memory.ReadModelStore
	store *query.PrivacyStore

	dead, private, living, kid uuid.UUID
	// open has a dead and a living partner, and the kid; closed is private;
	// withPrivate has the dead and the private partner.
	open, closed, withPrivate uuid.UUID

	livingName, livingBirth, livingOccupation, deadBirth uuid.UUID
	livingCitation, deadCitation, deadPrivateCitation    uuid.UUID
	livingMedia, deadMedia, deadPrivateMedia, openMedia  uuid.UUID
	mediaGroup                                           uuid.UUID // every media item's group
	association, livingLDS, openLDS                      uuid.UUID
}

// privacyExtensions are the extension structures kept from an import (#1858)
// on the tree's families and child link.
var privacyExtensions = []domain.GedcomExtension{{Lines: []domain.GedcomLine{{Level: 1, Tag: "_FREL", Value: "Natural"}}}}

// privacyMediaPath is the local file path of every media item of the tree; a
// reader below editor sees only its base name (#1678).
const privacyMediaPath = "/home/jane/photos/p.png"

func newPrivacyTree(t *testing.T) *privacyTree {
	t.Helper()
	ctx := context.Background()
	raw := memory.NewReadModelStore()
	tr := &privacyTree{raw: raw, store: query.NewPrivacyStore(raw)}
	main := domain.MainBranchID
	now := time.Now().UTC()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(given string, deathEvidence bool, restriction domain.Restriction) uuid.UUID {
		p := &repository.PersonReadModel{ID: uuid.New(), GivenName: given, Surname: "Smith", FullName: given + " Smith",
			Gender: domain.GenderFemale, BirthPlace: "Springfield", DeathEvidence: deathEvidence, Restriction: restriction,
			Notes: "about " + given, Version: 1, UpdatedAt: now}
		must(raw.SavePerson(ctx, main, p))
		return p.ID
	}
	tr.dead = person("Dora", true, "")
	tr.private = person("Petra", true, "confidential")
	tr.living = person("Lena", false, "")
	tr.kid = person("Kit", false, "")

	family := func(p1, p2 uuid.UUID, restriction domain.Restriction) uuid.UUID {
		f := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &p1, Partner2ID: &p2, RelationshipType: domain.RelationMarriage,
			MarriageDateRaw: "1 JAN 1950", MarriagePlace: "Chapel", Notes: "wed", Restriction: restriction, Version: 1, UpdatedAt: now,
			ReferenceNumbers: []domain.ReferenceNumber{{Value: "R1"}}, UIDs: []string{"U1"}, GedcomExtensions: privacyExtensions}
		must(raw.SaveFamily(ctx, main, f))
		must(raw.ReplaceFamilyExternalIDs(ctx, main, f.ID, []repository.FamilyExternalIDReadModel{{FamilyID: f.ID, Value: "F-" + f.ID.String()}}))
		return f.ID
	}
	tr.open = family(tr.dead, tr.living, "")
	tr.closed = family(tr.dead, tr.dead, "privacy")
	tr.withPrivate = family(tr.dead, tr.private, "")
	must(raw.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: tr.open, PersonID: tr.kid, RelationshipType: domain.ChildBiological, GedcomExtensions: privacyExtensions}))
	must(raw.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: tr.closed, PersonID: tr.dead, RelationshipType: domain.ChildBiological}))
	must(raw.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{PersonID: tr.kid, FatherID: &tr.dead, MotherID: &tr.living}))

	name := &repository.PersonNameReadModel{ID: uuid.New(), PersonID: tr.living, GivenName: "Lena", Surname: "Maiden", NameType: domain.NameTypeBirth, UpdatedAt: now}
	must(raw.SavePersonName(ctx, main, name))
	tr.livingName = name.ID
	for _, id := range []uuid.UUID{tr.dead, tr.living} {
		must(raw.ReplacePersonExternalIDs(ctx, main, id, []repository.PersonExternalIDReadModel{{PersonID: id, Value: "P-" + id.String()}}))
	}

	event := func(ownerType string, owner uuid.UUID, fact domain.FactType) uuid.UUID {
		e := &repository.EventReadModel{ID: uuid.New(), OwnerType: ownerType, OwnerID: owner, FactType: fact,
			DateRaw: "1990", Place: "Springfield", Version: 1, CreatedAt: now}
		must(raw.SaveEvent(ctx, main, e))
		return e.ID
	}
	tr.livingBirth = event("person", tr.living, domain.FactPersonBirth)
	tr.deadBirth = event("person", tr.dead, domain.FactPersonBirth)
	event("family", tr.open, domain.FactFamilyMarriage)
	event("family", tr.withPrivate, domain.FactFamilyMarriage)
	occupation := &repository.AttributeReadModel{ID: uuid.New(), PersonID: tr.living, FactType: domain.FactPersonOccupation, Value: "Pilot", Version: 1, CreatedAt: now}
	must(raw.SaveAttribute(ctx, main, occupation))
	tr.livingOccupation = occupation.ID

	source := &repository.SourceReadModel{ID: uuid.New(), SourceType: domain.SourceOther, Title: "Register", Version: 1, UpdatedAt: now}
	must(raw.SaveSource(ctx, main, source))
	citation := func(owner uuid.UUID, fact domain.FactType, restriction domain.Restriction) uuid.UUID {
		c := &repository.CitationReadModel{ID: uuid.New(), SourceID: source.ID, SourceTitle: source.Title, FactType: fact,
			FactOwnerID: owner, Restriction: restriction, Version: 1, CreatedAt: now}
		must(raw.SaveCitation(ctx, main, c))
		return c.ID
	}
	tr.livingCitation = citation(tr.living, domain.FactPersonBirth, "")
	tr.deadCitation = citation(tr.dead, domain.FactPersonBirth, "")
	tr.deadPrivateCitation = citation(tr.dead, domain.FactPersonBirth, "confidential")
	citation(tr.open, domain.FactFamilyMarriage, "")

	tr.mediaGroup = uuid.New()
	media := func(entityType string, owner uuid.UUID, restriction domain.Restriction, profilePhoto bool) uuid.UUID {
		m := &repository.MediaReadModel{ID: uuid.New(), EntityType: entityType, EntityID: owner, Title: "photo", MimeType: "image/png",
			MediaType: domain.MediaPhoto, Filename: "p.png", FileSize: 1, FileData: []byte{1}, ThumbnailData: []byte{2},
			Files:       []domain.MediaFile{{Path: privacyMediaPath}},
			Restriction: restriction, GroupID: &tr.mediaGroup, ProfilePhoto: profilePhoto, Version: 1, CreatedAt: now, UpdatedAt: now}
		must(raw.SaveMedia(ctx, main, m))
		return m.ID
	}
	// Lena's photo and Dora's private one are their profile photos (#1871).
	tr.livingMedia = media("person", tr.living, "", true)
	tr.deadMedia = media("person", tr.dead, "", false)
	tr.deadPrivateMedia = media("person", tr.dead, "confidential", true)
	tr.openMedia = media("family", tr.open, "", false)

	assoc := &repository.AssociationReadModel{ID: uuid.New(), PersonID: tr.dead, AssociateID: tr.living, Role: "godparent", Version: 1, UpdatedAt: now}
	must(raw.SaveAssociation(ctx, main, assoc))
	tr.association = assoc.ID
	must(raw.SaveAssociation(ctx, main, &repository.AssociationReadModel{ID: uuid.New(), PersonID: tr.dead, AssociateID: tr.dead, Role: "witness", Version: 1, UpdatedAt: now}))
	lds := func(person, family *uuid.UUID) uuid.UUID {
		o := &repository.LDSOrdinanceReadModel{ID: uuid.New(), Type: domain.LDSBaptism, TypeLabel: "Baptism (LDS)", PersonID: person, FamilyID: family, Version: 1, UpdatedAt: now}
		must(raw.SaveLDSOrdinance(ctx, o))
		return o.ID
	}
	tr.livingLDS = lds(&tr.living, nil)
	tr.openLDS = lds(nil, &tr.open)
	return tr
}

// The principals of ADR-008 §4, as contexts.
var (
	ownerCtx   = repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleOwner})
	editorCtx  = repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleEditor})
	viewerCtx  = repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleViewer})
	visitorCtx = repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleViewer, Anonymous: true})
	// A viewer when the owner has turned "viewers see living" off.
	strictViewerCtx = func() context.Context {
		settings := repository.DefaultTreeSettings()
		settings.ViewersSeeLiving = false
		return repository.ContextWithTreeSettings(viewerCtx, settings)
	}()
)

func givenNames(people []repository.PersonReadModel) []string {
	var names []string
	for _, p := range people {
		names = append(names, p.GivenName)
	}
	slices.Sort(names)
	return names
}

func TestPrivacyStore_Persons(t *testing.T) {
	tr := newPrivacyTree(t)
	main := domain.MainBranchID
	for _, id := range []uuid.UUID{tr.dead, tr.private, tr.living, tr.kid} {
		if err := tr.raw.SaveEvent(context.Background(), main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: id,
			FactType: domain.FactPersonBurial, Place: "Oakwood Cemetery", Version: 1, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		ctx  context.Context
		// listed are the people lists and searches return; shown are the
		// people GetPerson returns in full.
		listed      []string
		placeholder map[uuid.UUID]repository.Visibility
	}{
		{"owner", ownerCtx, []string{"Dora", "Kit", "Lena", "Petra"}, nil},
		{"editor", editorCtx, []string{"Dora", "Kit", "Lena", "Petra"}, nil},
		{"viewer", viewerCtx, []string{"Dora", "Kit", "Lena"}, map[uuid.UUID]repository.Visibility{tr.private: repository.Hidden}},
		{"viewer without living", strictViewerCtx, []string{"Dora"},
			map[uuid.UUID]repository.Visibility{tr.private: repository.Hidden, tr.living: repository.Placeholder, tr.kid: repository.Placeholder}},
		{"anonymous", visitorCtx, []string{"Dora"},
			map[uuid.UUID]repository.Visibility{tr.private: repository.Hidden, tr.living: repository.Placeholder, tr.kid: repository.Placeholder}},
		{"no principal", context.Background(), []string{"Dora"},
			map[uuid.UUID]repository.Visibility{tr.private: repository.Hidden, tr.living: repository.Placeholder, tr.kid: repository.Placeholder}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := tt.ctx
			list := repository.ListOptions{Limit: 10}
			for what, call := range map[string]func() ([]repository.PersonReadModel, int, error){
				"ListPersons": func() ([]repository.PersonReadModel, int, error) { return tr.store.ListPersons(ctx, list) },
				"SearchPersons": func() ([]repository.PersonReadModel, int, error) {
					return tr.store.SearchPersons(ctx, repository.SearchOptions{Query: "Smith", Limit: 10})
				},
				"GetPersonsBySurname": func() ([]repository.PersonReadModel, int, error) {
					return tr.store.GetPersonsBySurname(ctx, "Smith", list)
				},
				"GetPersonsByPlace": func() ([]repository.PersonReadModel, int, error) {
					return tr.store.GetPersonsByPlace(ctx, repository.PlaceID("springfield"), list)
				},
				"GetPersonsByCemetery": func() ([]repository.PersonReadModel, int, error) {
					return tr.store.GetPersonsByCemetery(ctx, "Oakwood Cemetery", list)
				},
			} {
				people, total, err := call()
				if err != nil || total != len(tt.listed) || !slices.Equal(givenNames(people), tt.listed) {
					t.Errorf("%s = %v (total %d), %v; want %v", what, givenNames(people), total, err, tt.listed)
				}
			}

			all := []uuid.UUID{tr.dead, tr.private, tr.living, tr.kid}
			batch, err := tr.store.GetPersonsByIDs(ctx, main, all)
			if err != nil || len(batch) != len(all) {
				t.Fatalf("GetPersonsByIDs = %d people, %v; want every slot kept", len(batch), err)
			}
			for _, id := range all {
				p, err := tr.store.GetPerson(ctx, main, id)
				if err != nil || p == nil {
					t.Fatalf("GetPerson(%s) = %v, %v", id, p, err)
				}
				want, protected := tt.placeholder[id]
				if !protected {
					want = repository.Visible
				}
				if p.Visibility != want {
					t.Errorf("GetPerson(%s).Visibility = %v, want %v", p.GivenName, p.Visibility, want)
				}
				if protected && (p.GivenName != "Living" || p.Surname != "" || p.Notes != "" || p.BirthPlace != "" || p.Gender != domain.GenderFemale) {
					t.Errorf("GetPerson placeholder = %+v, want only the ID, sex and \"Living\"", p)
				}
				inBatch := batch[slices.IndexFunc(batch, func(b repository.PersonReadModel) bool { return b.ID == id })]
				if inBatch.Visibility != want {
					t.Errorf("GetPersonsByIDs(%s).Visibility = %v, want %v", inBatch.GivenName, inBatch.Visibility, want)
				}

				names, err := tr.store.GetPersonNames(ctx, main, id)
				ids, err2 := tr.store.GetPersonExternalIDs(ctx, main, id)
				events, err3 := tr.store.ListEventsForPerson(ctx, main, id)
				citations, err4 := tr.store.GetCitationsForPerson(ctx, main, id)
				if err != nil || err2 != nil || err3 != nil || err4 != nil {
					t.Fatalf("person side tables: %v, %v, %v, %v", err, err2, err3, err4)
				}
				if protected && (len(names) > 0 || len(ids) > 0 || len(events) > 0 || len(citations) > 0) {
					t.Errorf("%s is protected but has names %v, external IDs %v, events %v, citations %v", id, names, ids, events, citations)
				}
			}

			name, err := tr.store.GetPersonName(ctx, main, tr.livingName)
			if err != nil || (name == nil) != (tt.placeholder[tr.living] != repository.Visible) {
				t.Errorf("GetPersonName of the living person = %v, %v", name, err)
			}
			byOwner, err := tr.store.ListPersonExternalIDs(ctx, main)
			if _, ok := byOwner[tr.living]; err != nil || ok == (tt.placeholder[tr.living] != repository.Visible) {
				t.Errorf("ListPersonExternalIDs lists the living person: %v, %v", ok, err)
			}
			if _, ok := byOwner[tr.dead]; !ok {
				t.Error("ListPersonExternalIDs dropped the dead person")
			}
			namesByOwner, err := tr.store.ListPersonNames(ctx, main)
			if _, ok := namesByOwner[tr.living]; err != nil || ok == (tt.placeholder[tr.living] != repository.Visible) {
				t.Errorf("ListPersonNames lists the living person: %v, %v", ok, err)
			}
		})
	}
}

func TestPrivacyStore_PersonFacts(t *testing.T) {
	tr := newPrivacyTree(t)
	main := domain.MainBranchID
	for _, ctx := range []context.Context{viewerCtx, visitorCtx} {
		livingShown := ctx == viewerCtx
		e, err := tr.store.GetEvent(ctx, main, tr.livingBirth)
		if err != nil || (e != nil) != livingShown {
			t.Errorf("GetEvent of the living person's birth = %v, %v; want shown %v", e, err, livingShown)
		}
		if e, _ := tr.store.GetEvent(ctx, main, tr.deadBirth); e == nil {
			t.Error("GetEvent hid the dead person's birth")
		}
		a, err := tr.store.GetAttribute(ctx, main, tr.livingOccupation)
		attrs, err2 := tr.store.ListAttributesForPerson(ctx, main, tr.living)
		if err != nil || err2 != nil || (a != nil) != livingShown || (len(attrs) > 0) != livingShown {
			t.Errorf("living person's attribute = %v, %v (%v, %v); want shown %v", a, attrs, err, err2, livingShown)
		}

		citations, err := tr.store.GetCitationsForPerson(ctx, main, tr.dead)
		if err != nil || len(citations) != 1 || citations[0].ID != tr.deadCitation {
			t.Errorf("GetCitationsForPerson(dead) = %v, %v; want the public citation only", citations, err)
		}
		citations, err = tr.store.GetCitationsForFact(ctx, main, domain.FactPersonBirth, tr.dead)
		if err != nil || len(citations) != 1 {
			t.Errorf("GetCitationsForFact(dead birth) = %v, %v; want the public citation only", citations, err)
		}
		citations, err = tr.store.GetCitationsForFactInstance(ctx, main, domain.FactPersonBirth, tr.living, tr.living)
		if err != nil || len(citations) > 0 && !livingShown {
			t.Errorf("GetCitationsForFactInstance(living birth) = %v, %v; want shown %v", citations, err, livingShown)
		}

		associations, err := tr.store.ListAssociationsForPerson(ctx, main, tr.dead)
		if err != nil || len(associations) != map[bool]int{true: 2, false: 1}[livingShown] {
			t.Errorf("ListAssociationsForPerson(dead) = %d, %v; want the one with a living associate dropped unless living people are shown", len(associations), err)
		}
		associations, err = tr.store.ListAssociationsForPerson(ctx, main, tr.living)
		if err != nil || (len(associations) > 0) != livingShown {
			t.Errorf("ListAssociationsForPerson(living) = %v, %v; want shown %v", associations, err, livingShown)
		}
		ordinances, err := tr.store.ListLDSOrdinancesForPerson(ctx, tr.living)
		if err != nil || (len(ordinances) > 0) != livingShown {
			t.Errorf("ListLDSOrdinancesForPerson(living) = %v, %v; want shown %v", ordinances, err, livingShown)
		}
	}
}

// A family's associations (#1981) are hidden with the family's facts, and one
// whose associate is protected is dropped, on the family's list and on the
// associate's.
func TestPrivacyStore_FamilyAssociations(t *testing.T) {
	tr := newPrivacyTree(t)
	main := domain.MainBranchID
	ctx := context.Background()
	now := time.Now().UTC()
	widowed := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.dead, Version: 1, UpdatedAt: now}
	if err := tr.raw.SaveFamily(ctx, main, widowed); err != nil {
		t.Fatal(err)
	}
	witness := func(familyID, associateID uuid.UUID) {
		t.Helper()
		a := &repository.AssociationReadModel{ID: uuid.New(), FamilyID: &familyID, FactType: domain.FactFamilyMarriage,
			FactID: &familyID, AssociateID: associateID, Role: "witness", Version: 1, UpdatedAt: now}
		if err := tr.raw.SaveAssociation(ctx, main, a); err != nil {
			t.Fatal(err)
		}
	}
	witness(widowed.ID, tr.dead)
	witness(widowed.ID, tr.living)
	witness(tr.open, tr.dead)
	witness(widowed.ID, uuid.Nil) // one with no record is no reason to hide it (#2121)

	for _, ctx := range []context.Context{viewerCtx, visitorCtx} {
		livingShown := ctx == viewerCtx
		got, err := tr.store.ListAssociationsForFamily(ctx, main, widowed.ID)
		if want := map[bool]int{true: 3, false: 2}[livingShown]; err != nil || len(got) != want {
			t.Errorf("ListAssociationsForFamily(widowed) = %d, %v; want %d", len(got), err, want)
		}
		got, err = tr.store.ListAssociationsForFamily(ctx, main, tr.open)
		if err != nil || (len(got) == 1) != livingShown {
			t.Errorf("ListAssociationsForFamily(open) = %v, %v; want shown %v, as its living partner is", got, err, livingShown)
		}
		got, err = tr.store.ListAssociationsForPerson(ctx, main, tr.dead)
		if err != nil || countFamilyOwned(got) != map[bool]int{true: 2, false: 1}[livingShown] {
			t.Errorf("ListAssociationsForPerson(dead) family-owned = %d, %v", countFamilyOwned(got), err)
		}
	}
}

func countFamilyOwned(associations []repository.AssociationReadModel) int {
	n := 0
	for _, a := range associations {
		if a.FamilyID != nil {
			n++
		}
	}
	return n
}

func TestPrivacyStore_Families(t *testing.T) {
	tr := newPrivacyTree(t)
	main := domain.MainBranchID
	ctx := visitorCtx

	open, err := tr.store.GetFamily(ctx, main, tr.open)
	if err != nil || open == nil {
		t.Fatalf("GetFamily(open) = %v, %v", open, err)
	}
	if open.Partner1GivenName != "Dora" || open.Partner2GivenName != "Living" || open.Partner2Surname != "" {
		t.Errorf("open family partners = %q %q / %q %q, want Dora and the placeholder",
			open.Partner1GivenName, open.Partner1Surname, open.Partner2GivenName, open.Partner2Surname)
	}
	if open.MarriageDateRaw != "" || open.MarriagePlace != "" || open.Notes != "" || open.ReferenceNumbers != nil || open.UIDs != nil || open.GedcomExtensions != nil {
		t.Errorf("a family with a living partner shows its facts: %+v", open)
	}
	if f, err := tr.store.GetFamily(ctx, main, tr.closed); err != nil || f != nil {
		t.Errorf("GetFamily(private) = %v, %v; want not found", f, err)
	}
	if f, _ := tr.store.GetFamily(ctx, main, tr.withPrivate); f == nil || f.Partner2GivenName != "Living" || f.MarriagePlace != "" {
		t.Errorf("GetFamily(private partner) = %+v; want the partner as placeholder and no facts", f)
	}
	if f, _ := tr.store.GetFamily(ownerCtx, main, tr.closed); f == nil || f.MarriagePlace != "Chapel" {
		t.Errorf("the owner's GetFamily(private) = %+v; want it in full", f)
	}

	families, total, err := tr.store.ListFamilies(ctx, repository.ListOptions{Limit: 10})
	if err != nil || total != 2 || len(families) != 2 {
		t.Errorf("ListFamilies = %d (total %d), %v; want the two that are not private", len(families), total, err)
	}
	for name, call := range map[string]func() ([]repository.FamilyReadModel, error){
		"GetFamiliesByIDs": func() ([]repository.FamilyReadModel, error) {
			return tr.store.GetFamiliesByIDs(ctx, main, []uuid.UUID{tr.open, tr.closed, tr.withPrivate})
		},
		"GetFamiliesForPerson": func() ([]repository.FamilyReadModel, error) { return tr.store.GetFamiliesForPerson(ctx, main, tr.dead) },
		"GetFamiliesForPersons": func() ([]repository.FamilyReadModel, error) {
			return tr.store.GetFamiliesForPersons(ctx, main, []uuid.UUID{tr.dead})
		},
	} {
		families, err := call()
		if err != nil || len(families) != 2 || slices.ContainsFunc(families, func(f repository.FamilyReadModel) bool { return f.ID == tr.closed }) {
			t.Errorf("%s = %d families, %v; want the private one dropped", name, len(families), err)
		}
	}
	if f, err := tr.store.GetChildFamily(ctx, main, tr.kid); err != nil || f == nil || f.Partner2GivenName != "Living" {
		t.Errorf("GetChildFamily(kid) = %+v, %v; want the open family, redacted", f, err)
	}
	if f, err := tr.store.GetChildFamily(ctx, main, tr.dead); err != nil || f != nil {
		t.Errorf("GetChildFamily(dead) = %+v, %v; want the private family hidden", f, err)
	}
	if families, err := tr.store.GetChildFamilies(ctx, main, tr.kid); err != nil || len(families) != 1 || families[0].Partner2GivenName != "Living" {
		t.Errorf("GetChildFamilies(kid) = %+v, %v; want the open family, redacted", families, err)
	}
	if families, err := tr.store.GetChildFamilies(ctx, main, tr.dead); err != nil || len(families) != 0 {
		t.Errorf("GetChildFamilies(dead) = %+v, %v; want the private family hidden", families, err)
	}
	if byPerson, err := tr.store.GetChildFamiliesByPersonIDs(ctx, main, []uuid.UUID{tr.kid, tr.dead}); err != nil || len(byPerson) != 1 || byPerson[tr.kid].Partner2GivenName != "Living" {
		t.Errorf("GetChildFamiliesByPersonIDs = %+v, %v; want the kid's open family only, redacted", byPerson, err)
	}

	children, err := tr.store.GetFamilyChildren(ctx, main, tr.open)
	if err != nil || len(children) != 1 || children[0].PersonGivenName != "Living" || children[0].GedcomExtensions != nil {
		t.Errorf("GetFamilyChildren(open) = %+v, %v; want the kid as placeholder, without the link's extensions", children, err)
	}
	if children, _ := tr.store.GetFamilyChildren(viewerCtx, main, tr.open); len(children) != 1 || children[0].GedcomExtensions == nil {
		t.Errorf("the viewer's GetFamilyChildren(open) = %+v; want the link's extensions", children)
	}
	for name, call := range map[string]func() ([]repository.FamilyChildReadModel, error){
		"GetFamilyChildrenByFamilyIDs": func() ([]repository.FamilyChildReadModel, error) {
			return tr.store.GetFamilyChildrenByFamilyIDs(ctx, main, []uuid.UUID{tr.open, tr.closed})
		},
		"ListAllFamilyChildren": func() ([]repository.FamilyChildReadModel, error) { return tr.store.ListAllFamilyChildren(ctx, main) },
	} {
		children, err := call()
		if err != nil || len(children) != 1 || children[0].FamilyID != tr.open || children[0].PersonGivenName != "Living" {
			t.Errorf("%s = %+v, %v; want the open family's kid only, as placeholder", name, children, err)
		}
	}
	kids, err := tr.store.GetChildrenOfFamily(ctx, main, tr.open)
	if err != nil || len(kids) != 1 || kids[0].Visibility != repository.Placeholder {
		t.Errorf("GetChildrenOfFamily(open) = %+v, %v; want the kid as placeholder", kids, err)
	}
	if kids, err := tr.store.GetChildrenOfFamily(ctx, main, tr.closed); err != nil || kids != nil {
		t.Errorf("GetChildrenOfFamily(private) = %+v, %v; want none", kids, err)
	}

	edge, err := tr.store.GetPedigreeEdge(ctx, main, tr.kid)
	if err != nil || edge == nil || edge.MotherName != "Living" || edge.FatherName == "Living" {
		t.Errorf("GetPedigreeEdge(kid) = %+v, %v; want the living mother as placeholder", edge, err)
	}
	edges, err := tr.store.GetPedigreeEdgesByPersonIDs(ctx, main, []uuid.UUID{tr.kid})
	if err != nil || len(edges) != 1 || edges[0].MotherName != "Living" {
		t.Errorf("GetPedigreeEdgesByPersonIDs(kid) = %+v, %v", edges, err)
	}

	ids, err := tr.store.GetFamilyExternalIDs(ctx, main, tr.open)
	if err != nil || len(ids) != 0 {
		t.Errorf("GetFamilyExternalIDs(open) = %v, %v; want none", ids, err)
	}
	byFamily, err := tr.store.ListFamilyExternalIDs(ctx, main)
	if err != nil || len(byFamily) != 0 {
		t.Errorf("ListFamilyExternalIDs = %v, %v; want every family's hidden", byFamily, err)
	}
	if events, err := tr.store.ListEventsForFamily(ctx, main, tr.open); err != nil || len(events) != 0 {
		t.Errorf("ListEventsForFamily(open) = %v, %v; want none", events, err)
	}
	if citations, err := tr.store.GetCitationsForFact(ctx, main, domain.FactFamilyMarriage, tr.open); err != nil || len(citations) != 0 {
		t.Errorf("GetCitationsForFact(open marriage) = %v, %v; want none", citations, err)
	}
	if ordinances, err := tr.store.ListLDSOrdinancesForFamily(ctx, tr.open); err != nil || len(ordinances) != 0 {
		t.Errorf("ListLDSOrdinancesForFamily(open) = %v, %v; want none", ordinances, err)
	}

	// A viewer who sees living people sees the open family in full.
	if f, _ := tr.store.GetFamily(viewerCtx, main, tr.open); f == nil || f.MarriagePlace != "Chapel" || f.Partner2GivenName != "Lena" || len(f.ReferenceNumbers) != 1 || len(f.UIDs) != 1 || len(f.GedcomExtensions) != 1 {
		t.Errorf("the viewer's GetFamily(open) = %+v; want it in full", f)
	}
	if events, _ := tr.store.ListEventsForFamily(viewerCtx, main, tr.open); len(events) != 1 {
		t.Errorf("the viewer's ListEventsForFamily(open) = %v; want the marriage", events)
	}
	if byFamily, _ := tr.store.ListFamilyExternalIDs(viewerCtx, main); len(byFamily) != 1 {
		t.Errorf("the viewer's ListFamilyExternalIDs = %v; want the open family's", byFamily)
	}
}

// The family pages mark each person they name with that person's privacy
// marks as the reader sees them: a visitor sees a protected partner, parent or
// spouse as a placeholder, and the owner sees the living verdict and private
// flag (#1413).
func TestFamilyService_MarksTheRelativesItNames(t *testing.T) {
	tr := newPrivacyTree(t)
	main := domain.MainBranchID
	kidsMarriage := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.kid, Partner2ID: &tr.private,
		RelationshipType: domain.RelationMarriage, Version: 1, UpdatedAt: time.Now().UTC()}
	if err := tr.raw.SaveFamily(context.Background(), main, kidsMarriage); err != nil {
		t.Fatal(err)
	}
	service := query.NewFamilyService(tr.store)
	dead, living := query.PersonMarks{}, query.PersonMarks{Living: true}
	hidden := query.PersonMarks{Living: true, Redacted: true} // the placeholder's (empty) facts read as living
	private := query.PersonMarks{Private: true}

	for _, tc := range []struct {
		name                                   string
		ctx                                    context.Context
		livingPartner, privateSpouse, livingMa query.PersonMarks
	}{
		{"owner", ownerCtx, living, private, living},
		{"visitor", visitorCtx, hidden, hidden, hidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, err := service.GetFamily(tc.ctx, main, tr.open)
			if err != nil {
				t.Fatal(err)
			}
			if family.Partner1Marks != dead || family.Partner2Marks != tc.livingPartner {
				t.Errorf("partners = %+v, %+v; want %+v, %+v", family.Partner1Marks, family.Partner2Marks, dead, tc.livingPartner)
			}
			if len(family.Children) != 1 || family.Children[0].PersonMarks != tc.livingPartner {
				t.Errorf("children = %+v; want the kid marked %+v", family.Children, tc.livingPartner)
			}

			list, err := service.ListFamilies(tc.ctx, query.ListFamiliesInput{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			listed := false
			for _, f := range list.Items {
				if f.ID != tr.open {
					continue
				}
				listed = true
				if f.Partner2Marks != tc.livingPartner {
					t.Errorf("listed partner2 = %+v, want %+v", f.Partner2Marks, tc.livingPartner)
				}
			}
			if !listed {
				t.Errorf("ListFamilies did not return family %s", tr.open)
			}

			sheet, err := service.GetGroupSheet(tc.ctx, main, tr.open)
			if err != nil {
				t.Fatal(err)
			}
			if len(sheet.Children) != 1 || sheet.Children[0].SpouseMarks == nil || *sheet.Children[0].SpouseMarks != tc.privateSpouse {
				t.Errorf("child's spouse marks = %+v; want %+v", sheet.Children, tc.privateSpouse)
			}
			sheet, err = service.GetGroupSheet(tc.ctx, main, kidsMarriage.ID)
			if err != nil {
				t.Fatal(err)
			}
			kid := sheet.Husband
			if kid == nil || kid.FatherMarks == nil || *kid.FatherMarks != dead || kid.MotherMarks == nil || *kid.MotherMarks != tc.livingMa {
				t.Errorf("kid's parents' marks = %+v; want father %+v, mother %+v", kid, dead, tc.livingMa)
			}
			if sheet.Wife == nil || sheet.Wife.FatherMarks != nil || sheet.Wife.MotherMarks != nil {
				t.Errorf("a partner with no parents has marks: %+v", sheet.Wife)
			}
		})
	}
}

// A private family's child-to-parents link is a gap in the pedigree, even
// when a visible family of the same partners links another child (ADR-008 §3).
func TestPrivacyStore_PrivateFamilyParentage(t *testing.T) {
	tr := newPrivacyTree(t)
	ctx := context.Background()
	main := domain.MainBranchID
	hal := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Hal", Surname: "Smith", DeathEvidence: true, Version: 1}
	secret := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.living, Partner2ID: &tr.dead, Restriction: "privacy", Version: 1}
	for _, err := range []error{
		tr.raw.SavePerson(ctx, main, hal),
		tr.raw.SaveFamily(ctx, main, secret),
		tr.raw.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: secret.ID, PersonID: hal.ID}),
		tr.raw.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{PersonID: hal.ID, FatherID: &tr.dead, MotherID: &tr.living, FatherName: "Dora", MotherName: "Lena"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name    string
		ctx     context.Context
		seesHal bool
		seesKid bool
	}{
		{"owner", ownerCtx, true, true},
		{"viewer", viewerCtx, false, true},
		{"anonymous", visitorCtx, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edge, err := tr.store.GetPedigreeEdge(tc.ctx, main, hal.ID)
			if err != nil || edge == nil || (edge.FatherID != nil) != tc.seesHal || (edge.MotherID != nil) != tc.seesHal {
				t.Errorf("GetPedigreeEdge(hal) = %+v, %v; want parents shown %v", edge, err, tc.seesHal)
			}
			if !tc.seesHal && (edge.FatherName != "" || edge.MotherName != "") {
				t.Errorf("GetPedigreeEdge(hal) = %+v; want no parent names", edge)
			}
			edges, err := tr.store.GetPedigreeEdgesByPersonIDs(tc.ctx, main, []uuid.UUID{hal.ID, tr.kid})
			if err != nil || len(edges) != 2 {
				t.Fatalf("GetPedigreeEdgesByPersonIDs = %+v, %v", edges, err)
			}
			for _, e := range edges {
				want := tc.seesKid
				if e.PersonID == hal.ID {
					want = tc.seesHal
				}
				if (e.FatherID != nil && e.MotherID != nil) != want {
					t.Errorf("edge %+v; want parents shown %v", e, want)
				}
			}
		})
	}
}

// A private family's link is kept when a family the reader may see records
// the same child with the same partners, and hidden when every such family
// is private (#1593). GEDCOM import can create this state, from two FAM
// records of the same partners that both list the child; the rows are written
// to the store directly to keep the test on the privacy rule.
func TestPrivacyStore_ParentageAlsoInAnotherFamily(t *testing.T) {
	for _, tc := range []struct {
		name        string
		restriction domain.Restriction // the second family's
		seesParents bool
	}{
		{"visible family", "", true},
		{"private family", "privacy", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newPrivacyTree(t)
			ctx := context.Background()
			main := domain.MainBranchID
			hal := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Hal", Surname: "Smith", DeathEvidence: true, Version: 1}
			secret := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.living, Partner2ID: &tr.dead, Restriction: "privacy", Version: 1}
			// Partners swapped to check the match ignores their order.
			other := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.dead, Partner2ID: &tr.living, Restriction: tc.restriction, Version: 1}
			for _, err := range []error{
				tr.raw.SavePerson(ctx, main, hal),
				tr.raw.SaveFamily(ctx, main, secret),
				tr.raw.SaveFamily(ctx, main, other),
				tr.raw.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: secret.ID, PersonID: hal.ID}),
				tr.raw.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: other.ID, PersonID: hal.ID}),
				tr.raw.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{PersonID: hal.ID, FatherID: &tr.dead, MotherID: &tr.living, FatherName: "Dora", MotherName: "Lena"}),
			} {
				if err != nil {
					t.Fatal(err)
				}
			}
			edge, err := tr.store.GetPedigreeEdge(viewerCtx, main, hal.ID)
			if err != nil || edge == nil || (edge.FatherID != nil) != tc.seesParents || (edge.MotherID != nil) != tc.seesParents {
				t.Errorf("GetPedigreeEdge(hal) = %+v, %v; want parents shown %v", edge, err, tc.seesParents)
			}
		})
	}
}

func TestPrivacyStore_Media(t *testing.T) {
	tr := newPrivacyTree(t)
	main := domain.MainBranchID
	tests := []struct {
		name     string
		ctx      context.Context
		shown    []uuid.UUID
		filePath string
	}{
		{"owner", ownerCtx, []uuid.UUID{tr.livingMedia, tr.deadMedia, tr.deadPrivateMedia, tr.openMedia}, privacyMediaPath},
		{"viewer", viewerCtx, []uuid.UUID{tr.livingMedia, tr.deadMedia, tr.openMedia}, "p.png"},
		{"anonymous", visitorCtx, []uuid.UUID{tr.deadMedia}, "p.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkPath := func(method string, m *repository.MediaReadModel) {
				t.Helper()
				if m != nil && (len(m.Files) != 1 || m.Files[0].Path != tt.filePath) {
					t.Errorf("%s: media %s files = %+v, want path %q", method, m.ID, m.Files, tt.filePath)
				}
			}
			for _, id := range []uuid.UUID{tr.livingMedia, tr.deadMedia, tr.deadPrivateMedia, tr.openMedia} {
				want := slices.Contains(tt.shown, id)
				m, err := tr.store.GetMedia(tt.ctx, main, id)
				data, err2 := tr.store.GetMediaWithData(tt.ctx, main, id)
				thumb, err3 := tr.store.GetMediaThumbnail(tt.ctx, main, id)
				if err != nil || err2 != nil || err3 != nil {
					t.Fatalf("media %s: %v, %v, %v", id, err, err2, err3)
				}
				if (m != nil) != want || (data != nil) != want || thumb.Empty() == want {
					t.Errorf("media %s: metadata %v, bytes %v, thumbnail %v; want shown %v", id, m != nil, data != nil, !thumb.Empty(), want)
				}
				checkPath("GetMedia", m)
				checkPath("GetMediaWithData", data)
			}
			for owner, entityType := range map[uuid.UUID]string{tr.living: "person", tr.dead: "person", tr.open: "family"} {
				items, total, err := tr.store.ListMediaForEntity(tt.ctx, entityType, owner, repository.ListOptions{Limit: 10})
				if err != nil || total != len(items) {
					t.Fatalf("ListMediaForEntity = %d (total %d), %v", len(items), total, err)
				}
				for _, m := range items {
					if !slices.Contains(tt.shown, m.ID) {
						t.Errorf("ListMediaForEntity(%s) lists hidden media %s", entityType, m.ID)
					}
					checkPath("ListMediaForEntity", &m)
				}
			}
			group, err := tr.store.ListMediaInGroup(tt.ctx, main, tr.mediaGroup)
			if err != nil {
				t.Fatalf("ListMediaInGroup: %v", err)
			}
			var listed []uuid.UUID
			for _, m := range group {
				listed = append(listed, m.ID)
				checkPath("ListMediaInGroup", &m)
			}
			if len(listed) != len(tt.shown) || slices.ContainsFunc(listed, func(id uuid.UUID) bool { return !slices.Contains(tt.shown, id) }) {
				t.Errorf("ListMediaInGroup = %v, want %v", listed, tt.shown)
			}
			all, err := tr.store.ListAllMedia(tt.ctx, main)
			if err != nil {
				t.Fatalf("ListAllMedia: %v", err)
			}
			listed = listed[:0]
			for _, m := range all {
				listed = append(listed, m.ID)
				checkPath("ListAllMedia", &m)
			}
			if len(listed) != len(tt.shown) || slices.ContainsFunc(listed, func(id uuid.UUID) bool { return !slices.Contains(tt.shown, id) }) {
				t.Errorf("ListAllMedia = %v, want %v", listed, tt.shown)
			}
			// A profile photo is listed only where the photo itself is shown (#1871).
			photos, err := tr.store.ListProfilePhotos(tt.ctx, main, []uuid.UUID{tr.living, tr.dead, tr.private})
			if err != nil {
				t.Fatalf("ListProfilePhotos: %v", err)
			}
			listed = listed[:0]
			for _, m := range photos {
				listed = append(listed, m.ID)
				checkPath("ListProfilePhotos", &m)
			}
			want := slices.DeleteFunc([]uuid.UUID{tr.livingMedia, tr.deadPrivateMedia}, func(id uuid.UUID) bool { return !slices.Contains(tt.shown, id) })
			if len(listed) != len(want) || slices.ContainsFunc(listed, func(id uuid.UUID) bool { return !slices.Contains(want, id) }) {
				t.Errorf("ListProfilePhotos = %v, want %v", listed, want)
			}
		})
	}
}

// A reader's list of media without a file leaves out private items and those of
// owners hidden from them, in its total too, and holds a copy whose file is
// stored on an item hidden from them, which shows them none (#1579, #2045).
func TestPrivacyStore_ListMediaAwaitingFile(t *testing.T) {
	tr := newPrivacyTree(t)
	main, branch := domain.MainBranchID, domain.BranchID(uuid.New())
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(title string, owner uuid.UUID, restriction domain.Restriction, group *uuid.UUID, data []byte) *repository.MediaReadModel {
		t.Helper()
		created = created.Add(time.Hour)
		m := &repository.MediaReadModel{ID: uuid.New(), EntityType: "person", EntityID: owner,
			Title: title, MimeType: "image/png", FileData: data, Files: []domain.MediaFile{{Path: privacyMediaPath}},
			Restriction: restriction, GroupID: group, Version: 1, CreatedAt: created, UpdatedAt: created}
		if err := tr.raw.SaveMedia(context.Background(), main, m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	hiddenHolder, shownHolder := uuid.New(), uuid.New()
	dead := add("dead", tr.dead, "", nil, nil)
	add("dead, private", tr.dead, "confidential", nil, nil)
	add("living", tr.living, "", nil, nil)
	add("private person", tr.private, "", nil, nil)
	add("hidden holder", tr.private, "", &hiddenHolder, []byte{1})
	add("copy of a hidden file", tr.dead, "", &hiddenHolder, nil)
	add("shown holder", tr.dead, "", &shownHolder, []byte{1})
	add("copy of a shown file", tr.dead, "", &shownHolder, nil)
	// The branch marks one item private.
	dead.Restriction = "confidential"
	if err := tr.raw.SaveMedia(context.Background(), branch, dead); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		ctx      context.Context
		want     []string // on main; the branch hides its last from all but the owner
		filePath string
	}{
		{"owner", ownerCtx, []string{"private person", "living", "dead, private", "dead"}, privacyMediaPath},
		{"viewer", viewerCtx, []string{"copy of a hidden file", "living", "dead"}, "p.png"},
		{"viewer without living", strictViewerCtx, []string{"copy of a hidden file", "dead"}, "p.png"},
		{"anonymous", visitorCtx, []string{"copy of a hidden file", "dead"}, "p.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			onBranch := tt.want
			if tt.name != "owner" {
				onBranch = tt.want[:len(tt.want)-1]
			}
			for on, want := range map[domain.BranchID][]string{main: tt.want, branch: onBranch} {
				var titles []string
				for offset := range want {
					items, total, err := tr.store.ListMediaAwaitingFile(tt.ctx, repository.ListOptions{Limit: 1, Offset: offset, BranchID: on})
					if err != nil || total != len(want) || len(items) != 1 {
						t.Fatalf("item %d = %v of %d, %v; want one of %d", offset, items, total, err, len(want))
					}
					titles = append(titles, items[0].Title)
					if len(items[0].Files) != 1 || items[0].Files[0].Path != tt.filePath {
						t.Errorf("%q files = %+v, want path %q", items[0].Title, items[0].Files, tt.filePath)
					}
				}
				if !slices.Equal(titles, want) {
					t.Errorf("branch %s = %q, want %q", on, titles, want)
				}
			}
		})
	}
}

// Every store method that returns media file references is one
// TestPrivacyStore_Media or TestPrivacyStore_ListMediaAwaitingFile checks reduces local paths, so a new one cannot
// leak them unnoticed (#1678).
func TestPrivacyStore_MediaReadsAreChecked(t *testing.T) {
	checked := []string{"GetMedia", "GetMediaWithData", "ListAllMedia", "ListMediaAwaitingFile", "ListMediaForEntity", "ListMediaInGroup", "ListProfilePhotos"}
	media := reflect.TypeOf(repository.MediaReadModel{})
	iface := reflect.TypeOf((*repository.ReadModelStore)(nil)).Elem()
	var returning []string
	for i := range iface.NumMethod() {
		m := iface.Method(i)
		for j := range m.Type.NumOut() {
			out := m.Type.Out(j)
			if out.Kind() == reflect.Pointer || out.Kind() == reflect.Slice {
				out = out.Elem()
			}
			if out == media {
				returning = append(returning, m.Name)
				break
			}
		}
	}
	if !slices.Equal(returning, checked) {
		t.Errorf("store methods returning media = %v, path reduction checked for %v", returning, checked)
	}
}

// For a principal who sees everything the decorator is the store it wraps:
// every method returns what the wrapped store returns, or panics where it
// panics, called with zero arguments on a seeded tree.
func TestPrivacyStore_EditorsSeeTheStoreUnchanged(t *testing.T) {
	tr := newPrivacyTree(t)
	iface := reflect.TypeOf((*repository.ReadModelStore)(nil)).Elem()
	decorated := reflect.ValueOf(tr.store)
	raw := reflect.ValueOf(tr.raw)
	// Reads first, so the writes' zero arguments change nothing they compare.
	var reads, writes []string
	for i := range iface.NumMethod() {
		name := iface.Method(i).Name
		if slices.ContainsFunc([]string{"Save", "Delete", "Replace", "Reset", "Set", "Clear", "Purge", "Record"}, func(prefix string) bool {
			return strings.HasPrefix(name, prefix)
		}) {
			writes = append(writes, name)
		} else {
			reads = append(reads, name)
		}
	}
	for _, name := range append(reads, writes...) {
		m, _ := iface.MethodByName(name)
		args := make([]reflect.Value, m.Type.NumIn())
		for i := range args {
			args[i] = reflect.Zero(m.Type.In(i))
		}
		args[0] = reflect.ValueOf(editorCtx)
		got, gotPanic := call(decorated.MethodByName(name), args)
		want, wantPanic := call(raw.MethodByName(name), args)
		if gotPanic != wantPanic {
			t.Errorf("%s: decorator panicked %v, store panicked %v", name, gotPanic, wantPanic)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: decorator returned %v, store %v", name, got, want)
		}
	}
}

// call calls m and returns its results as values, or reports that it
// panicked.
func call(m reflect.Value, args []reflect.Value) (out []any, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	for _, v := range m.Call(args) {
		out = append(out, v.Interface())
	}
	return out, false
}

// Photo tags follow their photo and redact their person (ADR-015 §2): the
// viewer sees the living but not the private, the visitor neither.
func TestPrivacyStore_MediaTags(t *testing.T) {
	tr := newPrivacyTree(t)
	ctx := context.Background()
	main := domain.MainBranchID
	now := time.Now().UTC()
	tag := func(media uuid.UUID, person uuid.UUID) uuid.UUID {
		t.Helper()
		now = now.Add(time.Second)
		row := &repository.MediaTagReadModel{ID: uuid.New(), MediaID: media, PersonID: &person, Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := tr.raw.SaveMediaTag(ctx, main, row); err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	onDead, onLiving, onPrivate := tag(tr.deadMedia, tr.dead), tag(tr.deadMedia, tr.living), tag(tr.deadMedia, tr.private)
	onLivingMedia := tag(tr.livingMedia, tr.dead)

	// shown is a tag as a principal sees it.
	type shown struct {
		person   *uuid.UUID
		redacted bool
	}
	tests := []struct {
		name string
		ctx  context.Context
		// tags is each tag as the principal sees it; a missing tag is hidden.
		tags map[uuid.UUID]shown
		// perPerson is how many tags each person's list holds.
		perPerson map[uuid.UUID]int
	}{
		{"owner", ownerCtx,
			map[uuid.UUID]shown{onDead: {&tr.dead, false}, onLiving: {&tr.living, false}, onPrivate: {&tr.private, false}, onLivingMedia: {&tr.dead, false}},
			map[uuid.UUID]int{tr.dead: 2, tr.living: 1, tr.private: 1}},
		{"viewer", viewerCtx,
			map[uuid.UUID]shown{onDead: {&tr.dead, false}, onLiving: {&tr.living, false}, onPrivate: {nil, false}, onLivingMedia: {&tr.dead, false}},
			map[uuid.UUID]int{tr.dead: 2, tr.living: 1, tr.private: 0}},
		{"anonymous", visitorCtx,
			map[uuid.UUID]shown{onDead: {&tr.dead, false}, onLiving: {&tr.living, true}, onPrivate: {nil, false}},
			map[uuid.UUID]int{tr.dead: 1, tr.living: 0, tr.private: 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, id := range []uuid.UUID{onDead, onLiving, onPrivate, onLivingMedia} {
				got, err := tr.store.GetMediaTag(tt.ctx, main, id)
				if err != nil {
					t.Fatal(err)
				}
				want, isShown := tt.tags[id]
				if (got != nil) != isShown {
					t.Fatalf("GetMediaTag(%s) = %+v, want shown %v", id, got, isShown)
				}
				if got != nil && (!reflect.DeepEqual(got.PersonID, want.person) || got.Redacted != want.redacted) {
					t.Errorf("GetMediaTag(%s) person %v redacted %v, want %v %v", id, got.PersonID, got.Redacted, want.person, want.redacted)
				}
			}
			_, livingPhotoShown := tt.tags[onLivingMedia]
			if listed, err := tr.store.ListMediaTagsForMedia(tt.ctx, main, tr.livingMedia); err != nil || (len(listed) == 1) != livingPhotoShown {
				t.Errorf("ListMediaTagsForMedia(the living person's photo) = %+v, %v; want shown %v", listed, err, livingPhotoShown)
			}
			for person, want := range tt.perPerson {
				if tags, err := tr.store.ListMediaTagsForPerson(tt.ctx, main, person); err != nil || len(tags) != want {
					t.Errorf("ListMediaTagsForPerson(%s) = %d tags, %v; want %d", person, len(tags), err, want)
				}
			}
			// Filtering in place leaves the store's own list whole (#2028).
			if raw, err := tr.raw.ListMediaTagsForPerson(ctx, main, tr.dead); err != nil || len(raw) != 2 || raw[0].ID != onDead || raw[1].ID != onLivingMedia {
				t.Errorf("store's ListMediaTagsForPerson(dead) after the filtered lists = %+v, %v; want both tags", raw, err)
			}
		})
	}
}
