package command

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// What a revert may not leave behind (ADR-019 §4 "Blockers"), checked on the
// replay once the plan's own events are projected onto it.

// wholeTable reads a table of the replay in one page: the memory store sorts
// the whole table for each.
const wholeTable = math.MaxInt32

// check collects the plan's blockers.
func (p *revertPlan) check(ctx context.Context) error {
	for _, check := range []func(context.Context) error{
		p.checkWritten, p.checkLeftBehind, p.checkNotes, p.checkKept, p.checkAncestry, p.checkMediaGroups,
	} {
		if err := check(ctx); err != nil {
			return err
		}
	}
	return nil
}

// block adds a blocker about item, once.
func (p *revertPlan) block(item *revertItem, kind RevertBlockerKind, refKind recordKind, refID uuid.UUID) {
	b := RevertBlocker{
		StreamID: item.id, EntityType: string(item.kind),
		ReferencedID: refID, ReferencedType: string(refKind), Kind: kind, action: item.action,
	}
	if !slices.Contains(p.blockers, b) {
		p.blockers = append(p.blockers, b)
	}
}

// checkWritten refuses a record the revert restores or edits that would refer
// to one main will not have.
func (p *revertPlan) checkWritten(ctx context.Context) error {
	for _, item := range p.items {
		if item.action != actRestore && item.action != actUpdate {
			continue
		}
		event, err := recordSpecs[item.kind].read(ctx, p.main, item.id)
		if err != nil {
			return err
		}
		if event == nil {
			// Something the revert deletes took it along; checkKept says so.
			continue
		}
		for _, ref := range refsOf(event) {
			there, err := p.hasAny(ctx, ref.kinds, ref.id)
			if err != nil {
				return err
			}
			if there || !p.wasOnMain(ref) || p.danglesNow(item, ref) {
				continue
			}
			if by := p.removerOf(ref); by != nil && by != item {
				p.block(by, RevertBlockerStillReferenced, item.kind, item.id)
				continue
			}
			p.block(item, RevertBlockerMissingReference, p.kindOf(ref), ref.id)
		}
	}
	return nil
}

// danglesNow reports whether the record holds the reference already and the
// revert does not set it, so it is no worse than main is.
func (p *revertPlan) danglesNow(item *revertItem, ref recordRef) bool {
	return item.action == actUpdate && !slices.Contains(item.undo, ref.field) && p.removerOf(ref) == nil
}

// kindOf is the kind of the record a reference names, by its stream when its
// field allows several.
func (p *revertPlan) kindOf(ref recordRef) recordKind {
	if len(ref.kinds) > 1 {
		if kind := recordKind(query.EntityTypeOfStream(p.main.streams[ref.id].streamType)); slices.Contains(ref.kinds, kind) {
			return kind
		}
		if p.names[ref.id] && slices.Contains(ref.kinds, kindName) {
			return kindName
		}
	}
	return ref.kinds[0]
}

// removerOf returns the item whose undoing removes what ref names, or nil.
func (p *revertPlan) removerOf(ref recordRef) *revertItem {
	for _, kind := range ref.kinds {
		if item := p.removed[recordKey{kind, ref.id}]; item != nil {
			return item
		}
	}
	return nil
}

func (p *revertPlan) hasAny(ctx context.Context, kinds []recordKind, id uuid.UUID) (bool, error) {
	for _, kind := range kinds {
		if there, err := isPresent(ctx, p.main, kind, id); err != nil || there {
			return there, err
		}
	}
	return false, nil
}

// checkLeftBehind refuses undoing a record that one of main's own still refers
// to.
func (p *revertPlan) checkLeftBehind(ctx context.Context) error {
	if len(p.removed) == 0 {
		return nil
	}
	look := func(kind recordKind, id uuid.UUID, refs []recordRef) {
		for _, ref := range refs {
			if by := p.removerOf(ref); by != nil {
				p.block(by, RevertBlockerStillReferenced, kind, id)
			}
		}
	}
	main := domain.MainBranchID
	families, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListFamilies)
	if err != nil {
		return fmt.Errorf("listing families: %w", err)
	}
	children, err := p.main.ListAllFamilyChildren(ctx, main)
	if err != nil {
		return fmt.Errorf("listing child links: %w", err)
	}
	for i := range families {
		look(kindFamily, families[i].ID, refsOf(restoredFamily(&families[i], nil, nil)))
	}
	for i := range children {
		look(kindFamily, children[i].FamilyID, []recordRef{{kinds: personKinds, id: children[i].PersonID}})
	}
	citations, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListCitations)
	if err != nil {
		return fmt.Errorf("listing citations: %w", err)
	}
	for i := range citations {
		c := &citations[i]
		look(kindCitation, c.ID, refsOf(domain.CitationRestored{CitationCreated: domain.CitationCreated{
			SourceID: c.SourceID, FactOwnerID: c.FactOwnerID, FactID: c.FactID,
		}}))
	}
	associations, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListAssociations)
	if err != nil {
		return fmt.Errorf("listing associations: %w", err)
	}
	for i := range associations {
		look(kindAssociation, associations[i].ID, refsOf(restoredAssociation(&associations[i])))
	}
	media, err := p.main.ListAllMedia(ctx, main)
	if err != nil {
		return fmt.Errorf("listing media: %w", err)
	}
	for i := range media {
		look(kindMedia, media[i].ID, refsOf(restoredItem(&media[i], media[i].EntityID)))
	}
	if err := p.lookAtResearch(ctx, look); err != nil {
		return err
	}
	ordinances, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListLDSOrdinances)
	if err != nil {
		return fmt.Errorf("listing ordinances: %w", err)
	}
	for _, o := range ordinances {
		for _, ref := range []struct {
			kind recordKind
			id   *uuid.UUID
		}{{kindPerson, o.PersonID}, {kindFamily, o.FamilyID}, {kindFamily, o.ParentFamilyID}} {
			if ref.id != nil {
				look("lds_ordinance", o.ID, []recordRef{{kinds: []recordKind{ref.kind}, id: *ref.id}})
			}
		}
	}
	return nil
}

func (p *revertPlan) lookAtResearch(ctx context.Context, look func(recordKind, uuid.UUID, []recordRef)) error {
	main := domain.MainBranchID
	analyses, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListEvidenceAnalyses)
	if err != nil {
		return fmt.Errorf("listing evidence analyses: %w", err)
	}
	for i := range analyses {
		event, err := restoredAnalysis(&analyses[i])
		if err != nil {
			return err
		}
		look(kindEvidenceAnalysis, analyses[i].ID, refsOf(event))
	}
	conflicts, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListEvidenceConflicts)
	if err != nil {
		return fmt.Errorf("listing evidence conflicts: %w", err)
	}
	for i := range conflicts {
		event, err := restoredConflict(&conflicts[i])
		if err != nil {
			return err
		}
		look(kindEvidenceConflict, conflicts[i].ID, refsOf(event))
	}
	proofs, err := repository.ListAllOn(ctx, main, wholeTable, p.main.ListProofSummaries)
	if err != nil {
		return fmt.Errorf("listing proof summaries: %w", err)
	}
	for i := range proofs {
		event, err := restoredProofSummary(&proofs[i])
		if err != nil {
			return err
		}
		look(kindProofSummary, proofs[i].ID, refsOf(event))
	}
	return nil
}

// checkNotes refuses undoing a note that main's records still point to, by its
// xref in their notes too, as DeleteNote does (#1376).
func (p *revertPlan) checkNotes(ctx context.Context) error {
	var notes []repository.NoteReadModel
	items := map[uuid.UUID]*revertItem{}
	for _, item := range p.items {
		if item.kind != kindNote || item.action != actDelete {
			continue
		}
		xref, _ := item.now["gedcom_xref"].(string)
		notes = append(notes, repository.NoteReadModel{ID: item.id, GedcomXref: xref})
		items[item.id] = item
	}
	if len(notes) == 0 {
		return nil
	}
	refs, err := gedcom.NotesReferences(ctx, p.main.ReadModelStore, domain.MainBranchID, notes)
	if err != nil {
		return fmt.Errorf("finding references to notes: %w", err)
	}
	for _, note := range notes {
		for _, ref := range refs[note.ID] {
			p.block(items[note.ID], RevertBlockerStillReferenced, recordKind(ref.Type), ref.ID)
		}
	}
	return nil
}

// checkKept refuses undoing a record that would take along one the caller
// keeps.
func (p *revertPlan) checkKept(ctx context.Context) error {
	for _, item := range p.items {
		if item.now == nil || item.action == actDelete {
			continue
		}
		by := p.removed[item.recordKey]
		if by == nil || slices.Contains(by.attached, item.recordKey) && !item.keep {
			continue
		}
		there, err := isPresent(ctx, p.main, item.kind, item.id)
		if err != nil {
			return err
		}
		if !there {
			p.block(by, RevertBlockerDeletesKept, item.kind, item.id)
		}
	}
	return nil
}

// checkAncestry refuses leaving a person their own ancestor.
func (p *revertPlan) checkAncestry(ctx context.Context) error {
	for _, item := range p.items {
		if item.kind != kindFamily || (item.action != actRestore && item.action != actUpdate) {
			continue
		}
		family, err := p.main.GetFamily(ctx, domain.MainBranchID, item.id)
		if err != nil {
			return err
		}
		if family == nil {
			continue
		}
		children, err := p.main.GetFamilyChildren(ctx, domain.MainBranchID, item.id)
		if err != nil {
			return err
		}
		ancestors, err := p.ancestorsOf(ctx, family.Partner1ID, family.Partner2ID)
		if err != nil {
			return err
		}
		for i := range children {
			if ancestors[children[i].PersonID] {
				p.block(item, RevertBlockerOwnAncestor, kindPerson, children[i].PersonID)
			}
		}
	}
	return nil
}

// ancestorsOf returns the persons and all their ancestors. It ends on a cycle.
func (p *revertPlan) ancestorsOf(ctx context.Context, persons ...*uuid.UUID) (map[uuid.UUID]bool, error) {
	seen := map[uuid.UUID]bool{}
	for len(persons) > 0 {
		id := persons[0]
		persons = persons[1:]
		if id == nil || seen[*id] {
			continue
		}
		seen[*id] = true
		families, err := p.main.GetChildFamilies(ctx, domain.MainBranchID, *id)
		if err != nil {
			return nil, fmt.Errorf("getting parents of %s: %w", *id, err)
		}
		for i := range families {
			persons = append(persons, families[i].Partner1ID, families[i].Partner2ID)
		}
	}
	return seen, nil
}

// checkMediaGroups refuses leaving the items of one media group with different
// private marks (#1676).
func (p *revertPlan) checkMediaGroups(ctx context.Context) error {
	for _, item := range p.items {
		if item.kind != kindMedia || (item.action != actRestore && !slices.Contains(item.undo, "restriction")) || item.action == actNothing {
			continue
		}
		media, err := p.main.GetMedia(ctx, domain.MainBranchID, item.id)
		if err != nil {
			return err
		}
		if media == nil || media.GroupID == nil {
			continue
		}
		group, err := p.main.ListMediaInGroup(ctx, domain.MainBranchID, *media.GroupID)
		if err != nil {
			return fmt.Errorf("listing media group: %w", err)
		}
		for i := range group {
			if group[i].Restriction.IsPrivate() != media.Restriction.IsPrivate() {
				p.block(item, RevertBlockerSplitsPrivate, kindMedia, group[i].ID)
			}
		}
	}
	return nil
}
