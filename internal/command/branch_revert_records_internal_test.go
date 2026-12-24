package command

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// updatedProjections name the projector method that applies each kind's
// *Updated event. An evidence conflict and a duplicate pair have none.
var updatedProjections = map[recordKind]string{
	kindPerson: "projectPersonUpdated", kindFamily: "projectFamilyUpdated", kindSource: "projectSourceUpdated",
	kindCitation: "projectCitationUpdated", kindNote: "projectNoteUpdated", kindMedia: "projectMediaUpdated",
	kindMediaTag: "projectMediaTagUpdated", kindLifeEvent: "projectLifeEventUpdated", kindAttribute: "projectAttributeUpdated",
	kindAssociation: "projectAssociationUpdated", kindEvidenceAnalysis: "projectEvidenceAnalysisUpdated",
	kindResearchLog: "projectResearchLogUpdated", kindProofSummary: "projectProofSummaryUpdated",
}

// notRevertedKeys are the change keys a revert does not set back.
var notRevertedKeys = map[recordKind][]string{
	// The group is left (#1868), and places are set whole.
	kindMedia: {"group_id", domain.MediaUnplaceFactChange, domain.MediaAddPlacesChange},
}

// TestRecordSpecs_CoverEveryChangeKey: a change key a kind's projection takes
// and its recordSpec does not list would be left out of a revert without a
// word.
func TestRecordSpecs_CoverEveryChangeKey(t *testing.T) {
	keys := projectionChangeKeys(t)
	for kind, spec := range recordSpecs {
		method, ok := updatedProjections[kind]
		if !ok {
			if kind != kindEvidenceConflict && kind != kindDuplicatePair {
				t.Errorf("%s: add its projection to updatedProjections", kind)
			}
			continue
		}
		if len(keys[method]) == 0 {
			t.Errorf("%s: found no change keys in %s", kind, method)
		}
		for _, key := range keys[method] {
			if !slices.Contains(spec.fields, key) && !slices.Contains(notRevertedKeys[kind], key) {
				t.Errorf("%s takes %q: add it to the fields of %s in recordSpecs, or to notRevertedKeys", method, key, kind)
			}
		}
		for _, field := range spec.fields {
			if !slices.Contains(keys[method], field) {
				t.Errorf("%s does not take %q, which recordSpecs lists for %s", method, field, kind)
			}
		}
	}
}

// projectionChangeKeys returns the keys each method of the projector switches
// on, as `switch key` over an event's changes.
func projectionChangeKeys(t *testing.T) map[string][]string {
	t.Helper()
	paths, err := filepath.Glob("../repository/projection*.go")
	if err != nil {
		t.Fatal(err)
	}
	var decls []ast.Decl
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		decls = append(decls, file.Decls...)
	}
	keys := map[string][]string{}
	for _, decl := range decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if tag, ok := sw.Tag.(*ast.Ident); !ok || tag.Name != "key" {
				return true
			}
			for _, clause := range sw.Body.List {
				for _, expr := range clause.(*ast.CaseClause).List {
					keys[fn.Name.Name] = append(keys[fn.Name.Name], changeKey(t, expr))
				}
			}
			return true
		})
	}
	return keys
}

func changeKey(t *testing.T, expr ast.Expr) string {
	t.Helper()
	switch e := expr.(type) {
	case *ast.BasicLit:
		key, err := strconv.Unquote(e.Value)
		if err != nil {
			t.Fatal(err)
		}
		return key
	case *ast.SelectorExpr:
		named := map[string]string{
			"MediaPlacesChange": domain.MediaPlacesChange, "MediaAddPlacesChange": domain.MediaAddPlacesChange,
			"MediaUnplaceFactChange": domain.MediaUnplaceFactChange,
		}
		if key, ok := named[e.Sel.Name]; ok {
			return key
		}
		t.Fatalf("add the value of domain.%s", e.Sel.Name)
	}
	t.Fatalf("a change key is a %T", expr)
	return ""
}

// TestRefsOf_CoverEveryReference: an id in a kind's restore payload that refsOf
// leaves out would be left dangling without a blocker.
func TestRefsOf_CoverEveryReference(t *testing.T) {
	notRefs := map[recordKind][]string{
		kindMedia:         {"group_id"},                 // not a record
		kindDuplicatePair: {"person1_id", "person2_id"}, // a dismissal outlives its persons
	}
	for kind, spec := range recordSpecs {
		empty, err := spec.decode([]byte("{}"))
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range reflect.VisibleFields(reflect.TypeOf(empty)) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			id := uuid.New()
			var value any
			switch field.Type {
			case reflect.TypeFor[uuid.UUID]():
				value = id
			case reflect.TypeFor[*uuid.UUID]():
				value = &id
			case reflect.TypeFor[[]uuid.UUID]():
				value = []uuid.UUID{id}
			default:
				continue
			}
			event := reflect.New(reflect.TypeOf(empty)).Elem()
			event.Set(reflect.ValueOf(empty))
			event.FieldByIndex(field.Index).Set(reflect.ValueOf(value))
			filled := event.Interface().(domain.Event)
			if name == "id" || filled.AggregateID() == id || slices.Contains(notRefs[kind], name) {
				continue
			}
			if !slices.ContainsFunc(refsOf(filled), func(ref recordRef) bool { return ref.id == id }) {
				t.Errorf("%s: refsOf does not return %q", kind, name)
			}
		}
	}
}

// TestBelongingFields_AreReferences: a field no reference of the kind has would
// silently leave the record out of its owner's added_to (#2269).
func TestBelongingFields_AreReferences(t *testing.T) {
	for kind, fields := range belongingFields {
		empty, err := recordSpecs[kind].decode([]byte("{}"))
		if err != nil {
			t.Fatal(err)
		}
		event := reflect.New(reflect.TypeOf(empty)).Elem()
		event.Set(reflect.ValueOf(empty))
		found := map[string]bool{}
		for _, field := range reflect.VisibleFields(event.Type()) {
			id := uuid.New()
			switch field.Type {
			case reflect.TypeFor[uuid.UUID]():
				event.FieldByIndex(field.Index).Set(reflect.ValueOf(id))
			case reflect.TypeFor[*uuid.UUID]():
				event.FieldByIndex(field.Index).Set(reflect.ValueOf(&id))
			default:
				continue
			}
			// Each alone, as an association has either a person or a family.
			for _, ref := range belongingRefs(kind, event.Interface().(domain.Event)) {
				found[ref.field] = true
			}
			event.FieldByIndex(field.Index).SetZero()
		}
		for _, field := range fields {
			if !found[field] {
				t.Errorf("%s: no reference is named %q", kind, field)
			}
		}
	}
}
