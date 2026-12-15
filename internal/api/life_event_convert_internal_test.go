package api

import (
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// A stored date that does not parse still reaches the client as written, with
// no year to order by and no calendar; its qualifier is the default exact, as
// for any date (#1954).
func TestConvertLifeEvent_UnparseableDate(t *testing.T) {
	e := convertLifeEvent(repository.EventReadModel{DateRaw: "the spring thaw"})
	if e.Date == nil || e.Date.Raw == nil || *e.Date.Raw != "the spring thaw" {
		t.Fatalf("date = %+v, want the raw text kept", e.Date)
	}
	if e.Date.Year != nil || e.Date.Month != nil || e.Date.Day != nil || e.Date.Calendar != nil || e.Date.GregorianYear != nil {
		t.Errorf("date = %+v, want no parsed parts", e.Date)
	}
	if e.Date.Qualifier == nil || *e.Date.Qualifier != DateQualifierExact {
		t.Errorf("qualifier = %v, want exact", e.Date.Qualifier)
	}
}
