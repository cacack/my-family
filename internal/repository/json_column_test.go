package repository

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

func TestUnmarshalJSONColumns(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	id := uuid.New()

	if got := UnmarshalAddress(nil, "repositories", id); got != nil {
		t.Errorf("empty address = %+v, want nil", got)
	}
	if got := UnmarshalAddress([]byte(`{"city":"Springfield"}`), "repositories", id); got == nil || got.City != "Springfield" {
		t.Errorf("valid address = %+v, want city Springfield", got)
	}
	if got := UnmarshalStrings([]byte(`["555-0100"]`), "submitters", "phone", id); !slices.Equal(got, []string{"555-0100"}) {
		t.Errorf("valid phone = %v", got)
	}
	if buf.Len() != 0 {
		t.Fatalf("valid input logged a warning: %s", buf.String())
	}

	if got := UnmarshalAddress([]byte(`{not json`), "repositories", id); got != nil {
		t.Errorf("corrupt address = %+v, want nil", got)
	}
	if got := UnmarshalStrings([]byte(`"not-a-list"`), "submitters", "email", id); got != nil {
		t.Errorf("corrupt email = %v, want nil", got)
	}

	logged := buf.String()
	for _, want := range []string{"table=repositories column=address", "table=submitters column=email", id.String()} {
		if !strings.Contains(logged, want) {
			t.Errorf("warning log missing %q:\n%s", want, logged)
		}
	}
}

// A record's REFNs (#1856) round-trip through MarshalJSONList and
// UnmarshalReferenceNumbers; an empty list is stored as NULL.
func TestReferenceNumbersJSONColumn(t *testing.T) {
	id := uuid.New()
	refns := []domain.ReferenceNumber{{Value: "12345", Type: "Record number"}, {Value: "77"}}
	data := MarshalJSONList(refns)
	if got := UnmarshalReferenceNumbers([]byte(data), "persons", id); !slices.Equal(got, refns) {
		t.Errorf("round trip = %+v, want %+v", got, refns)
	}
	if got := MarshalJSONList[domain.ReferenceNumber](nil); got != "" {
		t.Errorf("empty list = %q, want \"\"", got)
	}
	if got := UnmarshalReferenceNumbers(nil, "persons", id); got != nil {
		t.Errorf("NULL column = %+v, want nil", got)
	}
}

// A record's kept extension structures (#1858) round-trip through
// MarshalJSONList and UnmarshalGedcomExtensions; an empty list is stored as
// NULL and read back as none.
func TestGedcomExtensionsJSONColumn(t *testing.T) {
	id := uuid.New()
	ext := []domain.GedcomExtension{{Under: "DATA", Lines: []domain.GedcomLine{{Level: 1, Tag: "_WWW", Value: "https://example.com"}}}}
	data := MarshalJSONList(ext)
	if got := UnmarshalGedcomExtensions([]byte(data), "citations", id); len(got) != 1 || got[0].Under != "DATA" || !slices.Equal(got[0].Lines, ext[0].Lines) {
		t.Errorf("round trip = %+v, want %+v", got, ext)
	}
	if got := UnmarshalGedcomExtensions(nil, "citations", id); got != nil {
		t.Errorf("NULL column = %+v, want nil", got)
	}
}
