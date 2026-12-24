package integration_test

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// nilClearCase is one *Updated type: the created event that sets every
// optional field, and the change keys a nil must clear.
type nilClearCase struct {
	created string // event type of the record's creation
	idKey   string
	fields  string // the created event's payload, less its envelope and id
	keys    []string
	get     func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error)
}

const (
	nilClearOwner = "0b5f8d2e-0000-4000-8000-000000000001"
	nilClearOther = "0b5f8d2e-0000-4000-8000-000000000002"
)

var nilClearCases = map[string]nilClearCase{
	"PersonUpdated": {
		created: "PersonCreated", idKey: "person_id",
		fields: `{"given_name":"Avery","surname":"Sample","gender":"female","birth_date":{"raw":"1 JAN 1850","year":1850,"month":1,"day":1},
			"birth_place":"Testville","birth_place_lat":"N1.5","birth_place_long":"E2.5","birth_place_origin":{"source":"manual"},
			"death_date":{"raw":"1900","year":1900},"death_place":"Oldtown","death_place_lat":"N3.5","death_place_long":"E4.5",
			"death_place_origin":{"source":"manual"},"notes":"n","birth_notes":"bn","death_notes":"dn","research_status":"probable",
			"restriction":"confidential","living_override":"living"}`,
		keys: []string{"given_name", "surname", "gender", "birth_date", "birth_place", "birth_place_lat", "birth_place_long", "birth_place_origin",
			"death_date", "death_place", "death_place_lat", "death_place_long", "death_place_origin", "notes", "birth_notes", "death_notes",
			"research_status", "restriction", "living_override"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetPerson(ctx, domain.MainBranchID, id)
		},
	},
	"FamilyUpdated": {
		created: "FamilyCreated", idKey: "family_id",
		fields: `{"partner1_id":"` + nilClearOwner + `","partner2_id":"` + nilClearOther + `","relationship_type":"marriage",
			"marriage_date":{"raw":"1 JUN 1875","year":1875,"month":6,"day":1},"marriage_place":"Chapel","marriage_place_lat":"N1.5",
			"marriage_place_long":"E2.5","marriage_place_origin":{"source":"manual"},"restriction":"confidential"}`,
		keys: []string{"partner1_id", "partner2_id", "relationship_type", "marriage_date", "marriage_place", "marriage_place_lat",
			"marriage_place_long", "marriage_place_origin", "restriction"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetFamily(ctx, domain.MainBranchID, id)
		},
	},
	"SourceUpdated": {
		created: "SourceCreated", idKey: "source_id",
		fields: `{"source_type":"book","title":"Register","author":"A","publisher":"P","publish_date":{"raw":"1901","year":1901},"url":"https://example.test",
			"repository_id":"` + nilClearOther + `","repository_name":"Archive","collection_name":"C","call_number":"N1","notes":"n","restriction":"confidential"}`,
		keys: []string{"author", "publisher", "publish_date", "url", "repository_id", "repository_name", "collection_name",
			"call_number", "notes", "restriction"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetSource(ctx, domain.MainBranchID, id)
		},
	},
	"CitationUpdated": {
		created: "CitationCreated", idKey: "citation_id",
		fields: `{"source_id":"` + nilClearOther + `","fact_type":"person_birth","fact_owner_id":"` + nilClearOwner + `","fact_id":"` + nilClearOther + `",
			"page":"12","volume":"3","source_quality":"original","informant_type":"primary","evidence_type":"direct","quoted_text":"q",
			"entry_date":"1900","analysis":"a","template_id":"census","fields":{"line":"7"},"restriction":"confidential"}`,
		keys: []string{"fact_id", "page", "volume", "source_quality", "informant_type", "evidence_type", "quoted_text", "entry_date",
			"analysis", "template_id", "fields", "restriction"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetCitation(ctx, domain.MainBranchID, id)
		},
	},
	"MediaUpdated": {
		created: "MediaCreated", idKey: "media_id",
		fields: `{"entity_type":"person","entity_id":"` + nilClearOwner + `","title":"Portrait","description":"d","mime_type":"image/png",
			"media_type":"photo","filename":"p.png","file_size":1,"file_data":"AA==","crop_left":1,"crop_top":2,"crop_width":3,"crop_height":4,
			"files":[{"path":"a.png","format":"image/png"}],"format":"image/png","translations":["t"],"restriction":"confidential","profile_photo":true}`,
		keys: []string{"title", "description", "media_type", "crop_left", "crop_top", "crop_width", "crop_height", "files", "format",
			"translations", "restriction", "profile_photo"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetMedia(ctx, domain.MainBranchID, id)
		},
	},
	"MediaTagUpdated": {
		created: "MediaTagCreated", idKey: "tag_id",
		fields: `{"media_id":"` + nilClearOther + `","person_id":"` + nilClearOwner + `","left":1,"top":2,"width":3,"height":4}`,
		keys:   []string{"person_id", "width", "height"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetMediaTag(ctx, domain.MainBranchID, id)
		},
	},
	"LifeEventUpdated": {
		created: "LifeEventCreated", idKey: "event_id",
		fields: `{"person_id":"` + nilClearOwner + `","fact_type":"person_residence","date":{"raw":"1880","year":1880},"place":"Oldtown",
			"address":{"city":"Oldtown"},"description":"d","cause":"c","age":"30","is_negated":true,"type_detail":"td","notes":"n",
			"place_lat":"N1.5","place_long":"E2.5"}`,
		keys: []string{"date", "place", "address", "description", "cause", "age", "is_negated", "type_detail", "notes", "place_lat", "place_long"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetEvent(ctx, domain.MainBranchID, id)
		},
	},
	"AttributeUpdated": {
		created: "AttributeCreated", idKey: "attribute_id",
		fields: `{"person_id":"` + nilClearOwner + `","fact_type":"person_occupation","value":"Smith","date":{"raw":"1880","year":1880},"place":"Oldtown"}`,
		keys:   []string{"value", "date", "place"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetAttribute(ctx, domain.MainBranchID, id)
		},
	},
	"AssociationUpdated": {
		created: "AssociationCreated", idKey: "association_id",
		fields: `{"person_id":"` + nilClearOwner + `","associate_id":"` + nilClearOther + `","role":"witness","phrase":"p","notes":"n",
			"note_ids":["` + nilClearOther + `"]}`,
		keys: []string{"role", "phrase", "notes", "note_ids"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetAssociation(ctx, domain.MainBranchID, id)
		},
	},
	"NoteUpdated": {
		created: "NoteCreated", idKey: "note_id",
		fields: `{"text":"t","restriction":"confidential"}`,
		keys:   []string{"text", "restriction"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetNote(ctx, domain.MainBranchID, id)
		},
	},
	"EvidenceAnalysisUpdated": {
		created: "EvidenceAnalysisCreated", idKey: "analysis_id",
		fields: `{"fact_type":"person_birth","subject_id":"` + nilClearOwner + `","fact_id":"` + nilClearOther + `","citation_ids":["` + nilClearOther + `"],
			"conclusion":"c","research_status":"probable","notes":"n"}`,
		keys: []string{"fact_id", "citation_ids", "conclusion", "research_status", "notes"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetEvidenceAnalysis(ctx, domain.MainBranchID, id)
		},
	},
	"ResearchLogUpdated": {
		created: "ResearchLogCreated", idKey: "log_id",
		fields: `{"subject_id":"` + nilClearOwner + `","subject_type":"person","repository":"Archive","search_description":"s","outcome":"found",
			"notes":"n","search_date":"2020-01-02T03:04:05Z"}`,
		keys: []string{"repository", "search_description", "outcome", "notes"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetResearchLog(ctx, domain.MainBranchID, id)
		},
	},
	"ProofSummaryUpdated": {
		created: "ProofSummaryCreated", idKey: "summary_id",
		fields: `{"fact_type":"person_birth","subject_id":"` + nilClearOwner + `","fact_id":"` + nilClearOther + `","conclusion":"c","argument":"a",
			"analysis_ids":["` + nilClearOther + `"],"research_status":"probable"}`,
		keys: []string{"fact_id", "conclusion", "argument", "analysis_ids", "research_status"},
		get: func(ctx context.Context, rs repository.ReadModelStore, id uuid.UUID) (any, error) {
			return rs.GetProofSummary(ctx, domain.MainBranchID, id)
		},
	},
}

// TestUpdatedProjections_NilClears (#1613): a rollback, a restore and a merge
// revert set a field a version did not have to nil. Every *Updated type a
// branch may hold clears it: the row reads as if the record had been created
// without the field.
func TestUpdatedProjections_NilClears(t *testing.T) {
	for _, eventType := range command.BranchAwareEventTypes() {
		if !strings.HasSuffix(eventType, "Updated") {
			continue
		}
		if eventType == "NameUpdated" {
			continue // it carries the whole name, not a changes map
		}
		if _, ok := nilClearCases[eventType]; !ok {
			t.Errorf("%s has no nil-clear case; add one", eventType)
		}
	}
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			rs := backend.setup(t).read
			for eventType, tc := range nilClearCases {
				for _, key := range tc.keys {
					t.Run(eventType+"/"+key, func(t *testing.T) { checkNilClears(t, ctx, rs, eventType, tc, key) })
				}
			}
		})
	}
}

func checkNilClears(t *testing.T, ctx context.Context, rs repository.ReadModelStore, eventType string, tc nilClearCase, key string) {
	t.Helper()
	id := uuid.New()
	projector := repository.NewProjector(rs, nil)
	project := func(typ string, payload map[string]any, version int64) {
		t.Helper()
		payload = maps.Clone(payload)
		payload["id"], payload["timestamp"], payload[tc.idKey] = nilClearOther, "2020-01-02T03:04:05Z", id
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		stored := repository.StoredEvent{EventType: typ, Data: data}
		evt, err := stored.DecodeEvent()
		if err != nil {
			t.Fatalf("decode %s: %v", typ, err)
		}
		if err := projector.Project(ctx, evt, version, domain.MainBranchID); err != nil {
			t.Fatalf("project %s: %v", typ, err)
		}
	}
	row := func() string {
		t.Helper()
		r, err := tc.get(ctx, rs, id)
		if err != nil {
			t.Fatal(err)
		}
		return canonicalRowJSON(t, r)
	}
	var full map[string]any
	if err := json.Unmarshal([]byte(tc.fields), &full); err != nil {
		t.Fatal(err)
	}
	without := maps.Clone(full)
	delete(without, key)

	project(tc.created, without, 1)
	project(eventType, map[string]any{"changes": map[string]any{}}, 2)
	want := row()
	project(tc.created, full, 1)
	project(eventType, map[string]any{"changes": map[string]any{}}, 2)
	if set := row(); set == want {
		t.Fatalf("the row does not show %s, so its clear cannot be checked: %s", key, set)
	}
	project(eventType, map[string]any{"changes": map[string]any{key: nil}}, 2)
	if got := row(); got != want {
		t.Errorf("row after %s=nil:\n got %s\nwant %s", key, got, want)
	}
}
