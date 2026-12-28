package gedcom

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cacack/gedcom-go/v3/gedcom"
)

// Some programs, Ancestry among them, write a couple's events (MARR, DIV, ...)
// on each spouse's own record, which GEDCOM does not allow. gedcom-go types
// them into Individual.Events, but they are facts of the family, so the import
// moves them there before it reads the records (#1967).

// familyOnlyEvents are the event tags GEDCOM allows on a family record only.
var familyOnlyEvents = map[gedcom.EventType]bool{
	gedcom.EventMarriage:           true,
	gedcom.EventDivorce:            true,
	gedcom.EventMarriageBann:       true,
	gedcom.EventMarriageContract:   true,
	gedcom.EventMarriageLicense:    true,
	gedcom.EventMarriageSettlement: true,
	gedcom.EventAnnulment:          true,
	gedcom.EventEngagement:         true,
	gedcom.EventDivorceFiling:      true,
}

// eventIdentityTags are the substructures that say which event an event
// structure describes, beside its type and payload (sameEvent).
var eventIdentityTags = map[string]bool{"DATE": true, "PLAC": true, "TYPE": true, "CAUS": true, "ADDR": true}

// singleDetailTags are the structures a DATE or PLAC holds at most one of, so
// two that differ in one describe different events (sameEvent).
var singleDetailTags = map[string]bool{"TIME": true, "PHRASE": true, "FORM": true, "LANG": true, "MAP": true}

// moveFamilyEvents moves every family-only event on an individual of doc to
// the individual's family: onto the event there it repeats (sameEvent), which
// gains only what it lacks, or as an event of its own. With several families,
// it goes to the only one that already has it with its date or place, or with
// none of those, the only one whose other spouse has it. One that no single
// family can be told to hold is left out with a warning. No individual of doc
// has a family-only event afterwards.
//
// A moved event's lines move from the individual's raw tags to the family's
// too, less those the family's event already has, so what reads the raw tags
// (tagPathCounts, warnDroppedNestedNotes, warnDroppedCitations) agrees with
// what the import keeps. The lines of an event left out stay where they are
// and are reported as not kept.
func moveFamilyEvents(doc *gedcom.Document, result *ImportResult) {
	var holders []*gedcom.Record
	holderOf := make(map[string]*gedcom.Record)
	for _, rec := range doc.Records {
		if indi, ok := rec.GetIndividual(); ok && slices.ContainsFunc(indi.Events, isFamilyOnlyEvent) {
			holders = append(holders, rec)
			holderOf[rec.XRef] = rec
		}
	}
	if len(holders) == 0 {
		return
	}

	// The HUSB and WIFE lines are the authority on who is in a family, as in
	// parseFamily.
	families := make(map[string][]*gedcom.Record)
	for _, rec := range doc.Records {
		if fam, ok := rec.GetFamily(); ok {
			for _, spouse := range []string{fam.Husband, fam.Wife} {
				if spouse != "" && !slices.Contains(families[spouse], rec) {
					families[spouse] = append(families[spouse], rec)
				}
			}
		}
	}

	// Those with one family go first: their events can then tell which family
	// a spouse with several means.
	slices.SortStableFunc(holders, func(a, b *gedcom.Record) int {
		return min(len(families[a.XRef]), 2) - min(len(families[b.XRef]), 2)
	})
	// What the families have places all it can before the other spouse's copy is
	// asked, which by then holds only events not known to be of a family.
	for _, spouses := range []map[string]*gedcom.Record{nil, holderOf} {
		for _, rec := range holders {
			placeFamilyEvents(rec, families[rec.XRef], spouses, result)
		}
	}

	for _, rec := range holders {
		reason := "it is a family event, and the person is a spouse in no family of the file"
		if n := len(families[rec.XRef]); n > 0 {
			reason = fmt.Sprintf("it is a family event, and does not say which of the person's %d families it is of", n)
		}
		indi, _ := rec.GetIndividual()
		indi.Events = slices.DeleteFunc(indi.Events, func(event *gedcom.Event) bool {
			if !isFamilyOnlyEvent(event) {
				return false
			}
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Individual %s: %s not imported: %s", CutText(rec.XRef), describeEvent(event), reason))
			return true
		})
	}
}

// placeFamilyEvents moves each family-only event of the individual of rec
// whose family can be told (familyOfEvent) to it, and leaves the others.
func placeFamilyEvents(rec *gedcom.Record, families []*gedcom.Record, spouses map[string]*gedcom.Record, result *ImportResult) {
	indi, _ := rec.GetIndividual()
	var kept []*gedcom.Event
	for _, event := range indi.Events {
		if !isFamilyOnlyEvent(event) {
			kept = append(kept, event)
			continue
		}
		famRec := familyOfEvent(rec, event, families, spouses)
		if famRec == nil {
			kept = append(kept, event)
			continue
		}
		if event.Age != "" {
			// A family event cannot say which spouse an age is of.
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Individual %s: AGE %q of %s not imported: the event is kept on family %s, which has no age for one spouse",
					CutText(rec.XRef), CutText(event.Age), describeEvent(event), CutText(famRec.XRef)))
			event.Age = ""
		}
		moveEvent(rec, famRec, event)
	}
	indi.Events = kept
}

func isFamilyOnlyEvent(event *gedcom.Event) bool {
	return event != nil && familyOnlyEvents[event.Type]
}

// describeEvent names event in a warning, with its date and place, so the
// user can enter it by hand.
func describeEvent(event *gedcom.Event) string {
	name := string(event.Type)
	if event.IsNegative {
		name = "NO " + name
	}
	for _, detail := range []string{importedDate(event.Date, event.ParsedDate), event.PlaceName()} {
		if detail != "" {
			name += fmt.Sprintf(" %q", CutText(detail))
		}
	}
	return name
}

// familyOfEvent returns which of families, those the individual of rec is a
// spouse in, event belongs to, or nil when that can't be told. When none of
// several families has the event, the copy of it on another spouse tells;
// spouses are the individuals that may hold one, by XRef.
func familyOfEvent(rec *gedcom.Record, event *gedcom.Event, families []*gedcom.Record, spouses map[string]*gedcom.Record) *gedcom.Record {
	if len(families) == 1 {
		return families[0]
	}
	var matches []*gedcom.Record
	for _, famRec := range families {
		fam, _ := famRec.GetFamily()
		if _, certain := repeatedEvent(rec, event, famRec, fam.Events); certain {
			matches = append(matches, famRec)
		}
	}
	if len(matches) == 0 {
		for _, famRec := range families {
			fam, _ := famRec.GetFamily()
			for _, xref := range []string{fam.Husband, fam.Wife} {
				spouse := spouses[xref]
				if spouse == nil || spouse == rec {
					continue
				}
				indi, _ := spouse.GetIndividual()
				if _, certain := repeatedEvent(rec, event, spouse, indi.Events); certain {
					matches = append(matches, famRec)
				}
			}
		}
	}
	if len(matches) != 1 {
		return nil
	}
	return matches[0]
}

// repeatedEvent returns which of others, events of otherRec, event, on rec, is
// a copy of (sameEvent), or nil. It takes the first that gives event's date, or
// its place when it has no date, and then certain is true; with none of those,
// the first.
func repeatedEvent(rec *gedcom.Record, event *gedcom.Event, otherRec *gedcom.Record, others []*gedcom.Event) (same *gedcom.Event, certain bool) {
	block := eventBlock(rec, event)
	when := whenOrWhere(block)
	for _, other := range others {
		if other == nil || other.Type != event.Type {
			continue
		}
		otherBlock := eventBlock(otherRec, other)
		if !sameEvent(event, other, block, otherBlock) {
			continue
		}
		if when != "" && slices.ContainsFunc(substructures(otherBlock), func(sub []*gedcom.Tag) bool { return identityText(sub) == when }) {
			return other, true
		}
		if same == nil {
			same = other
		}
	}
	return same, false
}

// whenOrWhere returns the identityText of an event's DATE, or of its PLAC when it has
// no DATE, or "" when it has neither.
func whenOrWhere(block []*gedcom.Tag) string {
	place := ""
	for _, sub := range substructures(block) {
		switch sub[0].Tag {
		case "DATE":
			return identityText(sub)
		case "PLAC":
			place = identityText(sub)
		}
	}
	return place
}

// sameEvent reports whether a and b, with their raw lines, describe one event:
// they have the same type, and what one says of its date, place, type, cause,
// address and payload, the other says too, so neither adds to nor contradicts
// a mix of the two. "1 MARR Y" is thus the same as any marriage. What is under
// a DATE or PLAC, such as coordinates, may be on either, but not differ.
func sameEvent(a, b *gedcom.Event, aBlock, bBlock []*gedcom.Tag) bool {
	if a.Type != b.Type || a.IsNegative != b.IsNegative {
		return false
	}
	identity := func(event *gedcom.Event, block []*gedcom.Tag) map[string]bool {
		lines := make(map[string]bool)
		for _, sub := range substructures(block) {
			if eventIdentityTags[sub[0].Tag] {
				lines[identityText(sub)] = true
			}
		}
		if event.Description != "" {
			lines[event.Description] = true
		}
		return lines
	}
	covers := func(all, some map[string]bool) bool {
		for line := range some {
			if !all[line] {
				return false
			}
		}
		return true
	}
	aLines, bLines := identity(a, aBlock), identity(b, bBlock)
	return (covers(aLines, bLines) || covers(bLines, aLines)) && !detailsDiffer(aBlock, bBlock)
}

// detailsDiffer reports whether a DATE or PLAC the two events share has a
// structure it may hold only one of (singleDetailTags) that differs.
func detailsDiffer(aBlock, bBlock []*gedcom.Tag) bool {
	details := make(map[string]string)
	for _, sub := range substructures(aBlock) {
		for _, detail := range substructures(sub) {
			details[identityText(sub)+detail[0].Tag] = blockText(detail)
		}
	}
	for _, sub := range substructures(bBlock) {
		if !hasOwnDetails(sub) {
			continue
		}
		for _, detail := range substructures(sub) {
			text, ok := details[identityText(sub)+detail[0].Tag]
			if ok && singleDetailTags[detail[0].Tag] && text != blockText(detail) {
				return true
			}
		}
	}
	return false
}

// hasOwnDetails reports whether sub is a DATE or PLAC with a payload, which
// says when or where whatever is under it.
func hasOwnDetails(sub []*gedcom.Tag) bool {
	return (sub[0].Tag == "DATE" || sub[0].Tag == "PLAC") && strings.TrimSpace(sub[0].Value) != ""
}

// identityText is the text to tell by whether two events' substructures say
// the same: of a DATE or PLAC the payload alone, a date's in any case, and of
// any other all its lines.
func identityText(sub []*gedcom.Tag) string {
	if !hasOwnDetails(sub) {
		return blockText(sub)
	}
	payload := []*gedcom.Tag{sub[0]}
	for _, detail := range substructures(sub) {
		if tag := detail[0].Tag; tag == "CONT" || tag == "CONC" {
			payload = append(payload, detail...)
		}
	}
	if sub[0].Tag == "DATE" {
		return strings.ToUpper(blockText(payload))
	}
	return blockText(payload)
}

// moveEvent moves event and its lines from rec, an individual's, to famRec, a
// family's. The caller removes it from the individual's Events.
func moveEvent(rec, famRec *gedcom.Record, event *gedcom.Event) {
	fam, _ := famRec.GetFamily()
	block := eventBlock(rec, event)
	same, _ := repeatedEvent(rec, event, famRec, fam.Events)
	rec.Tags = slices.DeleteFunc(slices.Clone(rec.Tags), func(t *gedcom.Tag) bool { return slices.Contains(block, t) })
	if same == nil {
		fam.Events = append(fam.Events, event)
		famRec.Tags = slices.Concat(famRec.Tags, block)
		return
	}
	sameBlock := eventBlock(famRec, same)
	merged := mergeEvent(same, event, sameBlock, block)
	if len(sameBlock) == 0 {
		return // an event not read from lines has none to add to
	}
	start := slices.Index(famRec.Tags, sameBlock[0])
	famRec.Tags = slices.Concat(famRec.Tags[:start], merged, famRec.Tags[start+len(sameBlock):])
}

// mergeEvent adds to into what from, a copy of the same event (sameEvent),
// has and into does not, given the raw lines of both, and returns into's lines
// with those added. It covers every field the import reads of a family event.
func mergeEvent(into, from *gedcom.Event, intoBlock, fromBlock []*gedcom.Tag) []*gedcom.Tag {
	merged := slices.Clone(intoBlock)
	has := make(map[string][]*gedcom.Tag)
	for _, sub := range substructures(intoBlock) {
		has[identityText(sub)] = sub
	}
	seen := make(map[string]int) // substructures of from passed, by tag
	for _, sub := range substructures(fromBlock) {
		tag := sub[0].Tag
		i := seen[tag]
		seen[tag]++
		if tag == "CONT" || tag == "CONC" {
			continue // the payload's lines (below)
		}
		if there := has[identityText(sub)]; there != nil {
			if added := mergeDetails(into, from, there, sub); len(added) > 0 {
				end := slices.Index(merged, there[len(there)-1]) + 1
				merged = slices.Insert(merged, end, added...)
			}
			continue
		}
		merged = append(merged, sub...)
		switch tag {
		case "DATE":
			into.Date, into.ParsedDate = from.Date, from.ParsedDate
		case "PLAC":
			into.PlaceDetail = from.PlaceDetail
		case "TYPE":
			into.EventTypeDetail = from.EventTypeDetail
		case "CAUS":
			into.Cause = from.Cause
		case "ADDR":
			into.Address = from.Address
		// gedcom-go types one entry for each of these lines, in file order.
		case "SOUR":
			into.SourceCitations = appendAt(into.SourceCitations, from.SourceCitations, i)
		case "OBJE":
			into.Media = appendAt(into.Media, from.Media, i)
		case "ASSO":
			into.Associations = appendAt(into.Associations, from.Associations, i)
		default:
			if isExtensionTag(tag) && tag != "_UID" { // gedcom-go types _UID (Event.Tags)
				for _, t := range sub {
					relative := *t
					relative.Level--
					into.Tags = append(into.Tags, &relative)
				}
			}
		}
	}
	if into.Description == "" {
		into.Description = from.Description
	}
	into.Occurred = into.Occurred || from.Occurred
	into.NoteXRefs = appendMissing(into.NoteXRefs, from.NoteXRefs)
	into.InlineNotes = appendMissing(into.InlineNotes, from.InlineNotes)
	into.Phone = appendMissing(into.Phone, from.Phone)
	into.Email = appendMissing(into.Email, from.Email)
	into.Fax = appendMissing(into.Fax, from.Fax)
	into.Website = appendMissing(into.Website, from.Website)
	return merged
}

// mergeDetails adds to into what is under from's DATE or PLAC, the lines sub,
// and not under into's, the lines there, and returns the lines added. It
// covers what the import reads there: a date's phrase, and a place's form,
// coordinates and EXIDs.
func mergeDetails(into, from *gedcom.Event, there, sub []*gedcom.Tag) []*gedcom.Tag {
	has := make(map[string]bool)
	for _, detail := range substructures(there) {
		has[blockText(detail)] = true
	}
	var added []*gedcom.Tag
	exids := 0 // EXIDs of from passed
	for _, detail := range substructures(sub) {
		tag := detail[0].Tag
		if tag == "EXID" {
			exids++
		}
		if has[blockText(detail)] {
			continue
		}
		added = append(added, detail...)
		switch {
		case sub[0].Tag == "DATE" && tag == "PHRASE":
			into.Date, into.ParsedDate = from.Date, from.ParsedDate
		case sub[0].Tag != "PLAC" || into.PlaceDetail == nil || from.PlaceDetail == nil:
		case tag == "FORM":
			into.PlaceDetail.Form = from.PlaceDetail.Form
		case tag == "MAP":
			into.PlaceDetail.Coordinates = from.PlaceDetail.Coordinates
		case tag == "EXID":
			into.PlaceDetail.ExternalIDs = appendAt(into.PlaceDetail.ExternalIDs, from.PlaceDetail.ExternalIDs, exids-1)
		}
	}
	return added
}

// appendAt appends more[i] to values, if there is one: a file over the
// decoder's limits may have lines it typed no entry for.
func appendAt[T any](values, more []T, i int) []T {
	if i >= len(more) {
		return values
	}
	return append(values, more[i])
}

// appendMissing appends to values those of more it does not hold.
func appendMissing(values, more []string) []string {
	for _, v := range more {
		if !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	return values
}

// eventBlock returns the raw lines of event in rec: its own and those under
// it.
func eventBlock(rec *gedcom.Record, event *gedcom.Event) []*gedcom.Tag {
	start := slices.IndexFunc(rec.Tags, func(t *gedcom.Tag) bool { return t.Level == 1 && t.LineNumber == event.LineNumber })
	if start < 0 {
		return nil
	}
	end := start + 1
	for end < len(rec.Tags) && rec.Tags[end].Level > 1 {
		end++
	}
	return rec.Tags[start:end]
}

// substructures splits the lines of a structure into the structures directly
// under it, each with the lines under it.
func substructures(block []*gedcom.Tag) [][]*gedcom.Tag {
	var subs [][]*gedcom.Tag
	for i, t := range block {
		switch {
		case i == 0:
		case t.Level == block[0].Level+1:
			subs = append(subs, []*gedcom.Tag{t})
		case len(subs) > 0:
			subs[len(subs)-1] = append(subs[len(subs)-1], t)
		}
	}
	return subs
}

// blockText is the text of raw lines, to compare structures by.
func blockText(block []*gedcom.Tag) string {
	var b strings.Builder
	for _, t := range block {
		fmt.Fprintf(&b, "%d %s %s\n", t.Level, t.Tag, strings.TrimSpace(t.Value))
	}
	return b.String()
}
