package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// restoreEnums are valid values of the payload types that a store or a
// projection reads as more than text.
var restoreEnums = map[reflect.Type]any{
	reflect.TypeFor[domain.BaseEvent]():         domain.NewBaseEvent(),
	reflect.TypeFor[domain.GenDate]():           domain.ParseGenDate("1 JAN 1850"),
	reflect.TypeFor[time.Time]():                time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC),
	reflect.TypeFor[domain.Gender]():            domain.GenderFemale,
	reflect.TypeFor[domain.ResearchStatus]():    domain.ResearchStatusProbable,
	reflect.TypeFor[domain.Restriction]():       domain.Restriction("confidential"),
	reflect.TypeFor[domain.LivingOverride]():    domain.LivingOverrideDeceased,
	reflect.TypeFor[domain.NameType]():          domain.NameTypeMarried,
	reflect.TypeFor[domain.RelationType]():      domain.RelationMarriage,
	reflect.TypeFor[domain.ChildRelationType](): domain.ChildAdopted,
	reflect.TypeFor[domain.CoordinateOrigin]():  domain.CoordinateOrigin{Source: domain.CoordinateManual},
}

// fillEvent returns an event of type T with every payload field set, so a
// field a restore forgets shows as a difference, then lets set give it valid
// references.
func fillEvent[T any](set func(*T)) T {
	var event T
	fillValue(reflect.ValueOf(&event).Elem(), "event")
	set(&event)
	return event
}

func fillValue(v reflect.Value, name string) {
	if value, ok := restoreEnums[v.Type()]; ok {
		v.Set(reflect.ValueOf(value))
		return
	}
	if v.Type() == reflect.TypeFor[uuid.UUID]() {
		v.Set(reflect.ValueOf(uuid.New()))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillValue(v.Elem(), name)
	case reflect.Struct:
		for i := range v.NumField() {
			fillValue(v.Field(i), v.Type().Field(i).Name)
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillValue(v.Index(0), name)
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.ValueOf(name), reflect.ValueOf(name))
	case reflect.String:
		v.SetString(name)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint8:
		v.SetUint(7)
	default:
		panic("fillValue: unhandled kind " + v.Kind().String())
	}
}

// restoreTree is a tree written event by event, so that every field of every
// record is set, whatever the commands let a user set.
type restoreTree struct {
	t       *testing.T
	st      stores
	h       *command.Handler
	created map[uuid.UUID]domain.Event // the created events by stream
}

func newRestoreTree(t *testing.T, st stores) *restoreTree {
	return &restoreTree{t: t, st: st, h: command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots), created: map[uuid.UUID]domain.Event{}}
}

// write appends an event to its stream on main and projects it.
func (r *restoreTree) write(streamType string, event domain.Event) uuid.UUID {
	r.t.Helper()
	ctx := context.Background()
	id := event.AggregateID()
	version, err := r.st.events.GetStreamVersion(ctx, id, domain.MainBranchID)
	if err != nil {
		r.t.Fatal(err)
	}
	expected := version
	if version == 0 {
		expected = -1
		r.created[id] = event
	}
	if err := r.st.events.Append(ctx, id, streamType, []domain.Event{event}, expected, repository.MainScope); err != nil {
		r.t.Fatalf("append %s: %v", event.EventType(), err)
	}
	if err := repository.NewProjector(r.st.read, nil).Project(ctx, event, version+1, domain.MainBranchID); err != nil {
		r.t.Fatalf("project %s: %v", event.EventType(), err)
	}
	return id
}

func (r *restoreTree) person(given string) uuid.UUID {
	r.t.Helper()
	return r.write("person", domain.NewPersonCreated(domain.NewPerson(given, "Sample")))
}

// events returns the stream's stored events.
func (r *restoreTree) events(id uuid.UUID) []repository.StoredEvent {
	r.t.Helper()
	events, err := r.st.events.ReadStream(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return events
}

// payload is an event's payload as the log holds it, less its envelope.
func payload(t *testing.T, event any) map[string]any {
	t.Helper()
	b, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	delete(out, "id")
	delete(out, "timestamp")
	return out
}

// checkRestored checks that the stream ends in a restore event carrying the
// whole of what created it, less the fields no read model holds, after its
// delete-time events unchanged.
func (r *restoreTree) checkRestored(id uuid.UUID, before []repository.StoredEvent, except ...string) domain.Event {
	r.t.Helper()
	after := r.events(id)
	if len(after) <= len(before) {
		r.t.Fatalf("stream of %s gained no event", r.created[id].EventType())
	}
	for i, e := range before {
		if after[i].ID != e.ID || after[i].Version != e.Version || after[i].EventType != e.EventType || string(after[i].Data) != string(e.Data) {
			r.t.Errorf("event %d of stream %s changed", i, id)
		}
	}
	var restored domain.RestoredEvent
	for _, e := range after[len(before):] {
		decoded, err := e.DecodeEvent()
		if err != nil {
			r.t.Fatal(err)
		}
		if evt, ok := decoded.(domain.RestoredEvent); ok {
			if restored != nil {
				r.t.Errorf("stream %s was restored twice", id)
			}
			restored = evt
		}
	}
	if restored == nil {
		r.t.Fatalf("stream of %s was not restored: %+v", r.created[id].EventType(), after[len(before):])
	}
	want, got := payload(r.t, r.created[id]), payload(r.t, restored.Created())
	for _, field := range except {
		delete(want, field)
		delete(got, field)
	}
	if !reflect.DeepEqual(got, want) {
		r.t.Errorf("%s payload:\n got %v\nwant %v", restored.EventType(), got, want)
	}
	return restored
}

// contentOf is a row or a response less its versions and record times.
func contentOf(t *testing.T, value any) string {
	t.Helper()
	var generic any
	if err := json.Unmarshal([]byte(canonicalRowJSON(t, value)), &generic); err != nil {
		t.Fatal(err)
	}
	var strip func(v any)
	strip = func(v any) {
		switch val := v.(type) {
		case map[string]any:
			for _, key := range []string{"version", "created_at", "updated_at"} {
				delete(val, key)
			}
			for _, item := range val {
				strip(item)
			}
		case []any:
			for _, item := range val {
				strip(item)
			}
		}
	}
	strip(generic)
	out, err := json.Marshal(generic)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// diffAt returns where got and want part, with some of what comes before.
func diffAt(got, want string) string {
	at := 0
	for at < min(len(got), len(want)) && got[at] == want[at] {
		at++
	}
	window := func(s string) string { return s[max(0, min(at, len(s))-80):min(at+120, len(s))] }
	return fmt.Sprintf("\n got ...%s\nwant ...%s", window(got), window(want))
}

// must returns a read's value.
func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// TestRestorePerson_BringsBackEverything (#1613, ADR-019 §2) deletes a person
// with a full record of every kind that goes with them, and rolls them back to
// each version before the delete in turn: whichever is asked for, everything
// attached comes back as it was just before the delete, in one append of one
// restore event per record, and a rebuild from the log agrees.
func TestRestorePerson_BringsBackEverything(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			main := domain.MainBranchID
			st := backend.setup(t)
			r := newRestoreTree(t, st)
			server := newServer(t, st)

			friend, father, mother := r.person("Friend"), r.person("Father"), r.person("Mother")
			person := r.write("person", fillEvent(func(e *domain.PersonCreated) { e.GivenName, e.Surname = "Avery", "Sample" }))
			name := fillEvent(func(e *domain.NameAdded) { e.PersonID, e.GivenName, e.Surname = person, "Avery", "Sample" })
			other := fillEvent(func(e *domain.NameAdded) { e.PersonID, e.IsPrimary = person, false })
			r.write("person", name)
			r.write("person", other)
			since := time.Date(2021, 2, 3, 0, 0, 0, 0, time.UTC)
			r.write("person", domain.BrickWallSet{BaseEvent: domain.NewBaseEvent(), PersonID: person, Note: "no baptism", Since: since})
			r.write("person", domain.PersonUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: person, Changes: map[string]any{"notes": "Notes"}})

			parents := r.write("family", domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: uuid.New(), Partner1ID: &father, Partner2ID: &mother, RelationshipType: domain.RelationMarriage})
			r.write("family", fillEvent(func(e *domain.ChildLinkedToFamily) { e.FamilyID, e.PersonID = parents, person }))

			lifeEvent := r.write("event", fillEvent(func(e *domain.LifeEventCreated) {
				e.PersonID, e.FamilyID, e.FactType, e.GedcomXref = &person, nil, domain.FactPersonResidence, ""
			}))
			attribute := r.write("attribute", fillEvent(func(e *domain.AttributeCreated) {
				e.PersonID, e.FactType, e.GedcomXref = person, domain.FactPersonOccupation, ""
			}))
			source := r.write("source", domain.SourceCreated{BaseEvent: domain.NewBaseEvent(), SourceID: uuid.New(), SourceType: domain.SourceBook, Title: "Register"})
			citation := r.write("citation", fillEvent(func(e *domain.CitationCreated) {
				e.SourceID, e.FactType, e.FactOwnerID, e.FactID = source, domain.FactPersonResidence, person, &lifeEvent
			}))
			association := r.write("association", fillEvent(func(e *domain.AssociationCreated) {
				e.PersonID, e.AssociateID, e.FamilyID, e.FactType, e.FactID = person, friend, nil, domain.FactPersonResidence, &lifeEvent
			}))
			photo := r.write("media", fillEvent(func(e *domain.MediaCreated) {
				e.EntityType, e.EntityID, e.GroupID = "person", person, nil
				e.MimeType, e.MediaType = "image/png", domain.MediaPhoto
				e.FactType, e.FactID, e.CitationID = domain.FactPersonResidence, &lifeEvent, &citation
				e.MorePlaces = []domain.MediaPlace{{FactType: domain.FactPersonOccupation, FactID: &attribute}}
			}))
			tag := r.write("MediaTag", fillEvent(func(e *domain.MediaTagCreated) { e.MediaID, e.PersonID = photo, &friend }))
			friendPhoto := r.write("media", domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), EntityType: "person", EntityID: friend,
				Title: "Picnic", MimeType: "image/png", MediaType: domain.MediaPhoto, Filename: "p.png", FileSize: 1, FileData: []byte{1}})
			friendTag := r.write("MediaTag", domain.MediaTagCreated{BaseEvent: domain.NewBaseEvent(), TagID: uuid.New(), MediaID: friendPhoto, PersonID: &person, Left: 1, Top: 2})
			analysis := r.write("evidence_analysis", fillEvent(func(e *domain.EvidenceAnalysisCreated) {
				e.SubjectID, e.FactType, e.FactID, e.CitationIDs = person, domain.FactPersonResidence, &lifeEvent, []uuid.UUID{citation}
			}))
			conflict := r.write("evidence_conflict", fillEvent(func(e *domain.EvidenceConflictDetected) {
				e.SubjectID, e.FactType, e.FactID, e.Status = person, domain.FactPersonResidence, &lifeEvent, domain.ConflictStatusOpen
			}))
			r.write("evidence_conflict", domain.EvidenceConflictResolved{BaseEvent: domain.NewBaseEvent(), ConflictID: conflict, Resolution: "the census", Status: domain.ConflictStatusResolved})
			researchLog := r.write("research_log", fillEvent(func(e *domain.ResearchLogCreated) {
				e.SubjectID, e.SubjectType, e.Outcome = person, "person", domain.ResearchOutcomeFound
			}))
			proof := r.write("proof_summary", fillEvent(func(e *domain.ProofSummaryCreated) {
				e.SubjectID, e.FactType, e.FactID = person, domain.FactPersonResidence, &lifeEvent
			}))

			// attached is everything a restore brings back just as it was.
			attached := func(rs repository.ReadModelStore) map[string]string {
				rows := map[string]any{
					"names":        must[[]repository.PersonNameReadModel](t)(rs.GetPersonNames(ctx, main, person)),
					"external ids": must[[]repository.PersonExternalIDReadModel](t)(rs.GetPersonExternalIDs(ctx, main, person)),
					"life events":  must[[]repository.EventReadModel](t)(rs.ListEventsForPerson(ctx, main, person)),
					"attributes":   must[[]repository.AttributeReadModel](t)(rs.ListAttributesForPerson(ctx, main, person)),
					"citations":    must[[]repository.CitationReadModel](t)(rs.GetCitationsForPerson(ctx, main, person)),
					"associations": must[[]repository.AssociationReadModel](t)(rs.ListAssociationsForPerson(ctx, main, person)),
					"photo":        must[*repository.MediaReadModel](t)(rs.GetMediaWithData(ctx, main, photo)),
					"photo tags":   must[[]repository.MediaTagReadModel](t)(rs.ListMediaTagsForMedia(ctx, main, photo)),
					"tagged":       must[[]repository.MediaTagReadModel](t)(rs.ListMediaTagsForPerson(ctx, main, person)),
					"analyses":     must[[]repository.EvidenceAnalysisReadModel](t)(rs.GetAnalysesBySubject(ctx, main, person)),
					"conflicts":    must[[]repository.EvidenceConflictReadModel](t)(rs.GetConflictsForSubject(ctx, main, person)),
					"logs":         must[[]repository.ResearchLogReadModel](t)(rs.GetResearchLogsForSubject(ctx, main, person)),
					"proofs":       must[[]repository.ProofSummaryReadModel](t)(rs.GetProofSummariesBySubject(ctx, main, person)),
					"siblings":     must[[]repository.FamilyChildReadModel](t)(rs.GetFamilyChildren(ctx, main, parents)),
					"parents":      must[*repository.FamilyReadModel](t)(rs.GetFamily(ctx, main, parents)),
					"pedigree":     must[*repository.PedigreeEdge](t)(rs.GetPedigreeEdge(ctx, main, person)),
					"source":       must[*repository.SourceReadModel](t)(rs.GetSource(ctx, main, source)),
				}
				out := make(map[string]string, len(rows))
				for name, row := range rows {
					out[name] = contentOf(t, row)
				}
				return out
			}
			paths := []string{"/names", "/life-events", "/citations", "/associations"}
			responses := func() map[string]string {
				out := map[string]string{}
				for _, path := range paths {
					rec := do(t, server, http.MethodGet, "/api/v1/persons/"+person.String()+path, "")
					if rec.Code != http.StatusOK {
						t.Fatalf("GET %s: status = %d. Body: %s", path, rec.Code, rec.Body.String())
					}
					out[path] = contentOf(t, json.RawMessage(rec.Body.Bytes()))
				}
				return out
			}
			personRow := func(rs repository.ReadModelStore) string {
				return contentOf(t, must[*repository.PersonReadModel](t)(rs.GetPerson(ctx, main, person)))
			}
			wantRows, wantResponses, wantPerson := attached(st.read), responses(), personRow(st.read)

			cascaded := map[uuid.UUID][]string{
				lifeEvent: nil, attribute: nil, association: nil, tag: nil, analysis: nil, researchLog: nil, proof: nil,
				photo:    nil,
				conflict: {"status"}, // it carries the status the resolution gave it
			}
			for target := int64(1); target <= 5; target++ {
				t.Run(fmt.Sprintf("version %d", target), func(t *testing.T) {
					r.t = t
					before := map[uuid.UUID][]repository.StoredEvent{person: nil}
					for id := range cascaded {
						before[id] = r.events(id)
					}
					// As a merge may delete them: the command refuses to
					// delete a person linked to a family.
					r.write("person", domain.NewPersonDeleted(person, ""))
					before[person] = r.events(person)
					if got := attached(st.read); got["life events"] == wantRows["life events"] {
						t.Fatal("the delete removed no life event")
					}
					head := len(must[[]repository.StoredEvent](t)(st.events.ReadAll(ctx, 0, 1000)))

					res, err := r.h.RollbackPerson(ctx, person, target)
					if err != nil {
						t.Fatalf("rollback: %v", err)
					}
					if len(res.NotRestored) > 0 {
						t.Errorf("not restored: %+v", res.NotRestored)
					}

					for name, got := range attached(st.read) {
						if got != wantRows[name] {
							t.Errorf("%s: %s", name, diffAt(got, wantRows[name]))
						}
					}
					for path, got := range responses() {
						if got != wantResponses[path] {
							t.Errorf("GET %s: %s", path, diffAt(got, wantResponses[path]))
						}
					}
					if target == 5 {
						if got := personRow(st.read); got != wantPerson {
							t.Errorf("person: %s", diffAt(got, wantPerson))
						}
					}

					// One restore event per record, plus the links the delete took.
					want := []string{
						"AssociationRestored", "AttributeRestored", "ChildLinkedToFamily", "EvidenceAnalysisRestored",
						"EvidenceConflictRestored", "LifeEventRestored", "MediaRestored", "MediaTagRestored", "MediaTagUpdated",
						"PersonRestored", "ProofSummaryRestored", "ResearchLogRestored",
					}
					if len(res.Changes) > 0 {
						want = append(want, "PersonUpdated")
						slices.Sort(want)
					}
					var got []string
					for _, e := range must[[]repository.StoredEvent](t)(st.events.ReadAll(ctx, 0, 1000))[head:] {
						got = append(got, e.EventType)
					}
					slices.Sort(got)
					if !slices.Equal(got, want) {
						t.Errorf("the restore wrote %v, want %v", got, want)
					}
					for id, except := range cascaded {
						r.checkRestored(id, before[id], except...)
					}
					// The name parts live in the person's names.
					restored, ok := r.checkRestored(person, before[person], "name_prefix", "name_suffix", "surname_prefix", "nickname", "name_type").(domain.PersonRestored)
					if !ok || len(restored.Names) != 2 || restored.BrickWall == nil || !restored.BrickWall.Since.Equal(since) {
						t.Fatalf("PersonRestored = %+v", restored)
					}
					for _, added := range []domain.NameAdded{name, other} {
						i := slices.IndexFunc(restored.Names, func(n domain.RestoredName) bool { return n.NameID == added.NameID })
						if i < 0 {
							t.Fatalf("name %s not restored", added.NameID)
						}
						want := payload(t, added)
						delete(want, "person_id")
						if got := payload(t, restored.Names[i]); !reflect.DeepEqual(got, want) {
							t.Errorf("restored name:\n got %v\nwant %v", got, want)
						}
					}
				})
				r.t = t
			}

			// The friend's tag names the person again under its own id.
			if tags := must[[]repository.MediaTagReadModel](t)(st.read.ListMediaTagsForPerson(ctx, main, person)); len(tags) != 1 || tags[0].ID != friendTag {
				t.Errorf("tags of the person = %+v, want %s", tags, friendTag)
			}

			wantRows, wantPerson = attached(st.read), personRow(st.read)
			rebuilt := backend.setup(t)
			replayLog(t, ctx, st.events, rebuilt.read)
			for name, got := range attached(rebuilt.read) {
				if got != wantRows[name] {
					t.Errorf("replayed %s: %s", name, diffAt(got, wantRows[name]))
				}
			}
			if got := personRow(rebuilt.read); got != wantPerson {
				t.Errorf("replayed person: %s", diffAt(got, wantPerson))
			}
		})
	}
}

// TestRestoreFamilyAndSource_BringBackEverything (#1613) does the same for a
// family with its children, and for a source with its citations and media,
// deleted as a replayed merge may delete them: the commands refuse to delete a
// family with children or a source with citations.
func TestRestoreFamilyAndSource_BringBackEverything(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			main := domain.MainBranchID
			st := backend.setup(t)
			r := newRestoreTree(t, st)

			a, b, child, friend := r.person("Ann"), r.person("Ben"), r.person("Child"), r.person("Friend")
			family := r.write("family", fillEvent(func(e *domain.FamilyCreated) { e.Partner1ID, e.Partner2ID = &a, &b }))
			link := fillEvent(func(e *domain.ChildLinkedToFamily) { e.FamilyID, e.PersonID = family, child })
			r.write("family", link)
			wedding := r.write("event", fillEvent(func(e *domain.LifeEventCreated) {
				e.PersonID, e.FamilyID, e.FactType, e.GedcomXref = nil, &family, domain.FactFamilyEngagement, ""
			}))
			witness := r.write("association", fillEvent(func(e *domain.AssociationCreated) {
				e.PersonID, e.FamilyID, e.AssociateID, e.FactType, e.FactID = uuid.Nil, &family, friend, domain.FactFamilyEngagement, &wedding
			}))
			// An associate with no record (#2121).
			officiant := r.write("association", fillEvent(func(e *domain.AssociationCreated) {
				e.PersonID, e.FamilyID, e.AssociateID, e.FactType, e.FactID = uuid.Nil, &family, uuid.Nil, domain.FactFamilyEngagement, &wedding
				e.Role, e.Phrase = "officiator", "Jane Example"
			}))

			repo := r.write("Repository", domain.RepositoryCreated{BaseEvent: domain.NewBaseEvent(), RepositoryID: uuid.New(), Name: "Archive"})
			source := r.write("source", fillEvent(func(e *domain.SourceCreated) { e.SourceType, e.RepositoryID = domain.SourceBook, &repo }))
			citation := r.write("citation", fillEvent(func(e *domain.CitationCreated) {
				e.SourceID, e.FactType, e.FactOwnerID, e.FactID = source, domain.FactPersonBirth, a, &a
			}))
			scan := r.write("media", fillEvent(func(e *domain.MediaCreated) {
				e.EntityType, e.EntityID, e.GroupID, e.MediaType = "source", source, nil, domain.MediaPhoto
				e.FactType, e.FactID, e.CitationID, e.MorePlaces, e.ProfilePhoto = "", nil, nil, nil, false
			}))

			rows := func(rs repository.ReadModelStore) string {
				return contentOf(t, []any{
					must[*repository.FamilyReadModel](t)(rs.GetFamily(ctx, main, family)),
					must[[]repository.FamilyChildReadModel](t)(rs.GetFamilyChildren(ctx, main, family)),
					must[*repository.PedigreeEdge](t)(rs.GetPedigreeEdge(ctx, main, child)),
					must[[]repository.FamilyExternalIDReadModel](t)(rs.GetFamilyExternalIDs(ctx, main, family)),
					must[[]repository.EventReadModel](t)(rs.ListEventsForFamily(ctx, main, family)),
					must[[]repository.AssociationReadModel](t)(rs.ListAssociationsForFamily(ctx, main, family)),
					must[*repository.SourceReadModel](t)(rs.GetSource(ctx, main, source)),
					must[[]repository.SourceExternalIDReadModel](t)(rs.GetSourceExternalIDs(ctx, main, source)),
					must[*repository.CitationReadModel](t)(rs.GetCitation(ctx, main, citation)),
					must[[]repository.CitationExternalIDReadModel](t)(rs.GetCitationExternalIDs(ctx, main, citation)),
					must[*repository.MediaReadModel](t)(rs.GetMediaWithData(ctx, main, scan)),
				})
			}
			want := rows(st.read)

			before := map[uuid.UUID][]repository.StoredEvent{wedding: r.events(wedding), witness: r.events(witness), officiant: r.events(officiant), citation: r.events(citation), scan: r.events(scan)}
			r.write("family", domain.NewFamilyDeleted(family, ""))
			r.write("source", domain.NewSourceDeleted(source, ""))
			before[family], before[source] = r.events(family), r.events(source)

			for _, step := range []func() (*command.RollbackResult, error){
				func() (*command.RollbackResult, error) { return r.h.RollbackFamily(ctx, family, 2) },
				func() (*command.RollbackResult, error) { return r.h.RollbackSource(ctx, source, 1) },
			} {
				if res, err := step(); err != nil {
					t.Fatalf("rollback: %v", err)
				} else if len(res.NotRestored) > 0 {
					t.Errorf("not restored: %+v", res.NotRestored)
				}
			}
			if got := rows(st.read); got != want {
				t.Errorf("restored: %s", diffAt(got, want))
			}
			for id, events := range before {
				r.checkRestored(id, events)
			}
			restored, ok := r.checkRestored(family, before[family]).(domain.FamilyRestored)
			if !ok || len(restored.Children) != 1 {
				t.Fatalf("FamilyRestored = %+v, want one child", restored)
			}
			wantLink := payload(t, link)
			delete(wantLink, "family_id")
			if got := payload(t, restored.Children[0]); !reflect.DeepEqual(got, wantLink) {
				t.Errorf("restored child link:\n got %v\nwant %v", got, wantLink)
			}

			rebuilt := backend.setup(t)
			replayLog(t, ctx, st.events, rebuilt.read)
			if got := rows(rebuilt.read); got != want {
				t.Errorf("replayed: %s", diffAt(got, want))
			}
		})
	}
}

// TestRestorePerson_MediaTakesItsGroup (#1613): a copy of a photo restored
// with its owner takes the title, description and private mark the remaining
// copy has now, and leaves the file with that copy; it carries the file itself
// when no copy is left.
func TestRestorePerson_MediaTakesItsGroup(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			main := domain.MainBranchID
			st := backend.setup(t)
			r := newRestoreTree(t, st)
			h := r.h
			owner, friend := r.person("Owner"), r.person("Friend")
			file := []byte("\x89PNG\r\n\x1a\nnot much of a picture")
			group := uuid.New()
			item := func(person uuid.UUID, data []byte) uuid.UUID {
				return r.write("media", domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), EntityType: "person", EntityID: person,
					Title: "Portrait", MimeType: "image/png", MediaType: domain.MediaPhoto, Filename: "p.png", FileSize: int64(len(file)), FileData: data, ThumbnailData: data[:min(4, len(data))], GroupID: &group})
			}
			mine, copied := item(owner, file), item(friend, nil)
			deleteOwner := func() {
				t.Helper()
				version := must[int64](t)(st.events.GetStreamVersion(ctx, owner, main))
				if err := h.DeletePerson(ctx, command.DeletePersonInput{ID: owner, Version: version}); err != nil {
					t.Fatalf("delete: %v", err)
				}
			}
			restoredItem := func() *repository.MediaReadModel {
				t.Helper()
				if _, err := h.RollbackPerson(ctx, owner, 1); err != nil {
					t.Fatalf("rollback: %v", err)
				}
				m := must[*repository.MediaReadModel](t)(st.read.GetMediaWithData(ctx, main, mine))
				if m == nil {
					t.Fatal("the photo did not come back")
				}
				return m
			}

			deleteOwner()
			left := must[*repository.MediaReadModel](t)(st.read.GetMediaWithData(ctx, main, copied))
			if !bytes.Equal(left.FileData, file) {
				t.Fatal("the delete did not hand the file to the copy")
			}
			title, private := "Portrait, 1901", true
			if _, err := h.UpdateMedia(ctx, command.UpdateMediaInput{ID: copied, Title: &title, Private: &private, Version: left.Version}); err != nil {
				t.Fatalf("mark private: %v", err)
			}
			m := restoredItem()
			if !m.Restriction.IsPrivate() || m.Title != title || len(m.FileData) != 0 {
				t.Errorf("restored copy = title %q, restriction %q, %d bytes; want the copy's title, private, and no bytes", m.Title, m.Restriction, len(m.FileData))
			}

			// With no copy left, the restore holds the file.
			deleteOwner()
			if err := h.DeleteMedia(ctx, copied, must[int64](t)(st.events.GetStreamVersion(ctx, copied, main)), ""); err != nil {
				t.Fatalf("delete copy: %v", err)
			}
			m = restoredItem()
			if !bytes.Equal(m.FileData, file) || !bytes.Equal(m.ThumbnailData, file[:4]) || !m.Restriction.IsPrivate() || m.Title != title {
				t.Errorf("restored item = title %q, restriction %q, %d bytes; want its own title, private, with the file", m.Title, m.Restriction, len(m.FileData))
			}

			// And it can be restored again from the restore that carries it.
			deleteOwner()
			if m = restoredItem(); !bytes.Equal(m.FileData, file) {
				t.Errorf("second restore has %d bytes, want the file", len(m.FileData))
			}
		})
	}
}

// TestRollback_ClearsWhatAVersionLacked (#1613): a rollback of a live record to
// a version where a text or date field was unset clears it, for each record
// type rollback supports.
func TestRollback_ClearsWhatAVersionLacked(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			main := domain.MainBranchID
			st := backend.setup(t)
			r := newRestoreTree(t, st)
			owner := r.person("Owner")
			base := domain.NewBaseEvent
			source := uuid.New()

			for _, tc := range []struct {
				name     string
				created  domain.Event
				changes  map[string]any
				rollback func(context.Context, uuid.UUID, int64) (*command.RollbackResult, error)
				row      func(uuid.UUID) (any, error)
			}{
				{"Person", domain.PersonCreated{BaseEvent: base(), PersonID: uuid.New(), GivenName: "Avery"},
					map[string]any{"birth_date": "1 JAN 1850", "birth_place": "London", "notes": "Notes", "gender": "female", "research_status": "certain"},
					r.h.RollbackPerson, func(id uuid.UUID) (any, error) { return st.read.GetPerson(ctx, main, id) }},
				{"Family", domain.FamilyCreated{BaseEvent: base(), FamilyID: uuid.New(), Partner1ID: &owner},
					map[string]any{"marriage_date": "1 JAN 1850", "marriage_place": "London", "notes": "Notes"},
					r.h.RollbackFamily, func(id uuid.UUID) (any, error) { return st.read.GetFamily(ctx, main, id) }},
				{"Source", domain.SourceCreated{BaseEvent: base(), SourceID: source, SourceType: domain.SourceBook, Title: "Register"},
					map[string]any{"author": "Rector", "publish_date": "1850", "url": "https://example.com", "notes": "Notes"},
					r.h.RollbackSource, func(id uuid.UUID) (any, error) { return st.read.GetSource(ctx, main, id) }},
				{"Citation", domain.CitationCreated{BaseEvent: base(), CitationID: uuid.New(), SourceID: source, FactType: domain.FactPersonBirth, FactOwnerID: owner},
					map[string]any{"page": "12", "quoted_text": "born", "analysis": "sound", "entry_date": "1 JAN 1850"},
					r.h.RollbackCitation, func(id uuid.UUID) (any, error) { return st.read.GetCitation(ctx, main, id) }},
				{"Media", domain.MediaCreated{BaseEvent: base(), MediaID: uuid.New(), EntityType: "person", EntityID: owner, Title: "Portrait", MimeType: "image/png"},
					map[string]any{"description": "In oils", "crop_left": 1, "crop_top": 2, "crop_width": 3, "crop_height": 4},
					r.h.RollbackMedia, func(id uuid.UUID) (any, error) { return st.read.GetMedia(ctx, main, id) }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r.t = t
					id := r.write(tc.name, tc.created)
					want := contentOf(t, must[any](t)(tc.row(id)))
					update, err := repository.CanonicalizeChanges(updatedEvent(tc.name, id, tc.changes))
					if err != nil {
						t.Fatal(err)
					}
					r.write(tc.name, update)
					if contentOf(t, must[any](t)(tc.row(id))) == want {
						t.Fatal("the update changed nothing")
					}
					if _, err := tc.rollback(ctx, id, 1); err != nil {
						t.Fatalf("rollback: %v", err)
					}
					if got := contentOf(t, must[any](t)(tc.row(id))); got != want {
						t.Errorf("row: %s", diffAt(got, want))
					}
				})
				r.t = t
			}
		})
	}
}

func updatedEvent(entityType string, id uuid.UUID, changes map[string]any) domain.Event {
	switch entityType {
	case "Person":
		return domain.NewPersonUpdated(id, changes)
	case "Family":
		return domain.NewFamilyUpdated(id, changes)
	case "Source":
		return domain.NewSourceUpdated(id, changes)
	case "Citation":
		return domain.NewCitationUpdated(id, changes)
	}
	return domain.NewMediaUpdated(id, changes)
}

// TestNoteRestored_BringsTheNoteBack (PR-004): no restore cascades to a note,
// so its event is projected here on its own.
func TestNoteRestored_BringsTheNoteBack(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			r := newRestoreTree(t, st)
			created := fillEvent(func(*domain.NoteCreated) {})
			note := r.write("Note", created)
			want := contentOf(t, must[*repository.NoteReadModel](t)(st.read.GetNote(ctx, domain.MainBranchID, note)))
			r.write("Note", domain.NewNoteDeleted(note, ""))
			if row := must[*repository.NoteReadModel](t)(st.read.GetNote(ctx, domain.MainBranchID, note)); row != nil {
				t.Fatalf("deleted note = %+v", row)
			}
			r.write("Note", domain.NewNoteRestored(created))
			if got := contentOf(t, must[*repository.NoteReadModel](t)(st.read.GetNote(ctx, domain.MainBranchID, note))); got != want {
				t.Errorf("restored note: %s", diffAt(got, want))
			}
		})
	}
}
