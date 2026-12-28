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

// moveFamilyEvents moves every family-only event on an individual of doc to
// the individual's family: onto the event there it repeats (sameEvent), which
// gains only what it lacks, or as an event of its own. With several families,
// it goes to the only one that already has it with its date or place. One that no single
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
	for _, rec := range doc.Records {
		if indi, ok := rec.GetIndividual(); ok && slices.ContainsFunc(indi.Events, isFamilyOnlyEvent) {
			holders = append(holders, rec)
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
	for _, rec := range holders {
		indi, _ := rec.GetIndividual()
		var kept []*gedcom.Event
		for _, event := range indi.Events {
			if !isFamilyOnlyEvent(event) {
				kept = append(kept, event)
				continue
			}
			famRec, reason := familyOfEvent(rec, event, families[rec.XRef])
			if famRec == nil {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Individual %s: %s not imported: %s", CutText(rec.XRef), describeEvent(event), reason))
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
// spouse in, event belongs to, or nil and why that can't be told.
func familyOfEvent(rec *gedcom.Record, event *gedcom.Event, families []*gedcom.Record) (*gedcom.Record, string) {
	switch len(families) {
	case 0:
		return nil, "it is a family event, and the person is a spouse in no family of the file"
	case 1:
		return families[0], ""
	}
	var match *gedcom.Record
	for _, famRec := range families {
		if other, certain := repeatedEvent(rec, famRec, event); other == nil || !certain {
			continue
		}
		if match != nil {
			match = nil
			break
		}
		match = famRec
	}
	if match == nil {
		return nil, fmt.Sprintf("it is a family event, and does not say which of the person's %d families it is of", len(families))
	}
	return match, ""
}

// repeatedEvent returns the event of famRec's family that event, on rec, is a
// copy of (sameEvent), or nil. It takes the first that gives event's date, or
// its place when it has no date, and then certain is true; with none of those,
// the first.
func repeatedEvent(rec, famRec *gedcom.Record, event *gedcom.Event) (same *gedcom.Event, certain bool) {
	fam, _ := famRec.GetFamily()
	block := eventBlock(rec, event)
	when := whenOrWhere(block)
	for _, other := range fam.Events {
		if other == nil {
			continue
		}
		otherBlock := eventBlock(famRec, other)
		if !sameEvent(event, other, block, otherBlock) {
			continue
		}
		if when != "" && slices.ContainsFunc(substructures(otherBlock), func(sub []*gedcom.Tag) bool { return blockText(sub) == when }) {
			return other, true
		}
		if same == nil {
			same = other
		}
	}
	return same, false
}

// whenOrWhere returns the text of an event's DATE, or of its PLAC when it has
// no DATE, or "" when it has neither.
func whenOrWhere(block []*gedcom.Tag) string {
	place := ""
	for _, sub := range substructures(block) {
		switch sub[0].Tag {
		case "DATE":
			return blockText(sub)
		case "PLAC":
			place = blockText(sub)
		}
	}
	return place
}

// sameEvent reports whether a and b, with their raw lines, describe one event:
// they have the same type, and what one says of its date, place, type, cause,
// address and payload, the other says too, so neither adds to nor contradicts
// a mix of the two. "1 MARR Y" is thus the same as any marriage.
func sameEvent(a, b *gedcom.Event, aBlock, bBlock []*gedcom.Tag) bool {
	if a.Type != b.Type || a.IsNegative != b.IsNegative {
		return false
	}
	identity := func(event *gedcom.Event, block []*gedcom.Tag) map[string]bool {
		lines := make(map[string]bool)
		for _, sub := range substructures(block) {
			if eventIdentityTags[sub[0].Tag] {
				lines[blockText(sub)] = true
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
	return covers(aLines, bLines) || covers(bLines, aLines)
}

// moveEvent moves event and its lines from rec, an individual's, to famRec, a
// family's. The caller removes it from the individual's Events.
func moveEvent(rec, famRec *gedcom.Record, event *gedcom.Event) {
	fam, _ := famRec.GetFamily()
	block := eventBlock(rec, event)
	same, _ := repeatedEvent(rec, famRec, event)
	rec.Tags = slices.DeleteFunc(slices.Clone(rec.Tags), func(t *gedcom.Tag) bool { return slices.Contains(block, t) })
	if same == nil {
		fam.Events = append(fam.Events, event)
		famRec.Tags = slices.Concat(famRec.Tags, block)
		return
	}
	sameBlock := eventBlock(famRec, same)
	added := mergeEvent(same, event, sameBlock, block)
	if len(sameBlock) == 0 {
		return // an event not read from lines has none to add to
	}
	end := slices.Index(famRec.Tags, sameBlock[len(sameBlock)-1]) + 1
	famRec.Tags = slices.Concat(famRec.Tags[:end], added, famRec.Tags[end:])
}

// mergeEvent adds to into what from, a copy of the same event (sameEvent),
// has and into does not, given the raw lines of both, and returns the lines
// added. It covers every field the import reads of a family event.
func mergeEvent(into, from *gedcom.Event, intoBlock, fromBlock []*gedcom.Tag) []*gedcom.Tag {
	has := make(map[string]bool)
	for _, sub := range substructures(intoBlock) {
		has[blockText(sub)] = true
	}
	var added []*gedcom.Tag
	seen := make(map[string]int) // substructures of from passed, by tag
	for _, sub := range substructures(fromBlock) {
		tag := sub[0].Tag
		i := seen[tag]
		seen[tag]++
		if tag == "CONT" || tag == "CONC" || has[blockText(sub)] {
			continue // the payload's lines (below), or already there
		}
		added = append(added, sub...)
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

// substructures splits the lines of a level-1 structure into its level-2
// structures, each with the lines under it.
func substructures(block []*gedcom.Tag) [][]*gedcom.Tag {
	var subs [][]*gedcom.Tag
	for i, t := range block {
		switch {
		case i == 0:
		case t.Level == 2:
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
