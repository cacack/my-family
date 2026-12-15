package repository

import (
	"cmp"
	"slices"

	"github.com/cacack/my-family/internal/domain"
)

// MarkLegacyDeathDetail sets HoldsRecordDetail on the death life event of
// events, a person's life events, that an import made with v0.16 to v0.19
// built from the cause, age and address of the DEAT the person record holds,
// which the record has no fields for (#2063). Those imports did not mark it
// (the flag came with #1721), and nothing marks it on replay, so without this
// it would read as a competing death an editor can delete, losing that detail.
//
// It marks nothing when one of the person's deaths is already marked (an
// import since #1721) or the person record holds no death. Otherwise it marks
// the earliest created (then lowest ID) dateless, placeless death with no
// notes, TYPE or descriptor that holds a cause, age or address: the importer
// wrote the merged event first, before any competing bare death it kept
// apart, and birth and death rows come only from an import (CreateLifeEvent
// refuses them), so a later one is a competing death that stays deletable.
//
// A row with a descriptor is never marked. The importers kept a bare death
// with a descriptor apart, and dropped the merged row when the record DEAT
// left it nothing to hold, so "1 DEAT Drowned" with a CAUS beside a dated
// DEAT is a competing row of exactly that shape, whichever version imported
// it, and nothing in the log tells it from a merged row that took the record
// DEAT's own descriptor. That merged row (a record DEAT with a descriptor
// and a cause, age or address) is left deletable rather than refusing the
// competing one for good. Without a descriptor the rule is exact: a bare
// death without one is merged unless its detail conflicts with the merged
// row's, which is then kept and is the earlier. An import since #1721 marks
// the merged row, so the rule never applies to one.
func MarkLegacyDeathDetail(person *PersonReadModel, events []EventReadModel) {
	if person == nil || !hasRecordDeath(person) {
		return
	}
	legacy := -1
	for i, e := range events {
		if e.FactType != domain.FactPersonDeath {
			continue
		}
		if e.HoldsRecordDetail {
			return
		}
		if !legacyDeathDetailShape(e) {
			continue
		}
		if legacy < 0 || cmp.Or(e.CreatedAt.Compare(events[legacy].CreatedAt),
			slices.Compare(e.ID[:], events[legacy].ID[:])) < 0 {
			legacy = i
		}
	}
	if legacy >= 0 {
		events[legacy].HoldsRecordDetail = true
	}
}

// hasRecordDeath reports whether the person record holds a death: the DEAT
// an import keeps there has a date, place, notes or TYPE (a bare one is a
// life event instead).
func hasRecordDeath(p *PersonReadModel) bool {
	return p.DeathDateRaw != "" || p.DeathPlace != "" || p.DeathPlaceLat != nil || p.DeathPlaceLong != nil ||
		p.DeathNotes != "" || p.DeathTypeDetail != ""
}

// legacyDeathDetailShape reports whether e has the shape of the merged death
// a pre-#1721 import built for the record DEAT's own detail: nothing the
// record holds of a death, no descriptor (see MarkLegacyDeathDetail), and a
// cause, age or address the record cannot hold.
func legacyDeathDetailShape(e EventReadModel) bool {
	return !e.IsNegated && e.DateRaw == "" && e.Place == "" && e.PlaceLat == nil && e.PlaceLong == nil &&
		e.Notes == "" && e.TypeDetail == "" && e.Description == "" && (e.Cause != "" || e.Age != "" || e.Address != nil)
}
