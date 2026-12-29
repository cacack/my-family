package repository

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Projector handles event-to-read-model projections.
type Projector struct {
	readStore     ReadModelStore
	branchStore   BranchStore
	snapshotStore SnapshotStore

	// citationCounts, when not nil, tallies the citations projected per
	// source instead of saving each one's source (see
	// WithDeferredCitationCounts).
	citationCounts map[citationCountKey]citationTally
}

// citationTally is the citations of a source projected since the last flush,
// and when the latest was made.
type citationTally struct {
	n  int
	at time.Time
}

// citationCountKey is a source on a branch, whose citations are tallied.
type citationCountKey struct {
	branchID domain.BranchID
	sourceID uuid.UUID
}

// WithDeferredCitationCounts returns a copy of p that tallies the citations
// it projects per source rather than saving the source with each one, until
// FlushCitationCounts saves each source once. A GEDCOM import projects in one
// transaction (ADR-018), where saving a source once per citation is quadratic
// on PostgreSQL: each update leaves a row version the transaction cannot
// prune, and the next one walks them all.
func (p *Projector) WithDeferredCitationCounts() *Projector {
	deferred := *p
	deferred.citationCounts = make(map[citationCountKey]citationTally)
	return &deferred
}

// FlushCitationCounts adds the citations tallied since the last flush to
// their sources' counts, saving each source once, as of its latest citation.
// It does nothing for a projector that does not defer them.
func (p *Projector) FlushCitationCounts(ctx context.Context) error {
	for key, tally := range p.citationCounts {
		source, err := p.readStore.GetSource(ctx, key.branchID, key.sourceID)
		if err != nil {
			return fmt.Errorf("count the citations of source %s: %w", key.sourceID, err)
		}
		if source == nil {
			continue
		}
		source.CitationCount += tally.n
		source.UpdatedAt = tally.at
		if err := p.readStore.SaveSource(ctx, key.branchID, source); err != nil {
			return fmt.Errorf("count the citations of source %s: %w", key.sourceID, err)
		}
	}
	clear(p.citationCounts)
	return nil
}

// NewProjector creates a new projector with the given read model store and
// branch registry store. branchStore may be nil: in that case the three
// branch-lifecycle handlers no-op (slice routing never needs branchStore). The
// production construction sites (api/server.go, cmd/myfamily/main.go) supply a
// real BranchStore; test/command callers that never emit branch events pass nil.
//
// The snapshot registry is left unwired — use NewProjectorWithSnapshots when the
// projector must also handle snapshot lifecycle events.
func NewProjector(readStore ReadModelStore, branchStore BranchStore) *Projector {
	return NewProjectorWithSnapshots(readStore, branchStore, nil)
}

// NewProjectorWithSnapshots creates a projector that also routes snapshot
// lifecycle events into the given snapshot registry (issue #624). Like
// branchStore, snapshotStore may be nil, in which case the two snapshot handlers
// no-op. It is a separate constructor rather than a third parameter on
// NewProjector so the ~110 existing call sites that never emit snapshot events
// stay untouched — the same layering NewHandler/NewHandlerWithBranches uses.
func NewProjectorWithSnapshots(readStore ReadModelStore, branchStore BranchStore, snapshotStore SnapshotStore) *Projector {
	return &Projector{readStore: readStore, branchStore: branchStore, snapshotStore: snapshotStore}
}

// Project applies a domain event to the read model on the given branch. A zero
// branchID (domain.MainBranchID) reproduces pre-branch, main-only behavior.
// Only the branch-scoped entities — the #669 slice (Person, PersonName, Person
// EXID, Family, Family EXID, FamilyChild, PedigreeEdge), the person/family
// facts (LifeEvent, Attribute, Association; #757), the evidence (Source,
// SourceExternalID, Citation, Note; #758), media metadata (#759) and the GPS
// artifacts (EvidenceAnalysis, EvidenceConflict, ResearchLog, ProofSummary;
// #760) — honor branchID; all other handlers ignore it and write main-only.
func (p *Projector) Project(ctx context.Context, event domain.Event, version int64, branchID domain.BranchID) error {
	switch e := event.(type) {
	case domain.PersonCreated:
		return p.projectPersonCreated(ctx, e, version, branchID)
	case domain.PersonUpdated:
		return p.projectPersonUpdated(ctx, e, version, branchID)
	case domain.PersonDeleted:
		return p.projectPersonDeleted(ctx, e, branchID)
	case domain.FamilyCreated:
		return p.projectFamilyCreated(ctx, e, version, branchID)
	case domain.FamilyUpdated:
		return p.projectFamilyUpdated(ctx, e, version, branchID)
	case domain.ChildLinkedToFamily:
		return p.projectChildLinked(ctx, e, version, branchID)
	case domain.ChildUnlinkedFromFamily:
		return p.projectChildUnlinked(ctx, e, version, branchID)
	case domain.FamilyDeleted:
		return p.projectFamilyDeleted(ctx, e, branchID)
	case domain.SourceCreated:
		return p.projectSourceCreated(ctx, e, version, branchID)
	case domain.SourceUpdated:
		return p.projectSourceUpdated(ctx, e, version, branchID)
	case domain.SourceDeleted:
		return p.projectSourceDeleted(ctx, e, branchID)
	case domain.CitationCreated:
		return p.projectCitationCreated(ctx, e, version, branchID)
	case domain.CitationUpdated:
		return p.projectCitationUpdated(ctx, e, version, branchID)
	case domain.CitationDeleted:
		return p.projectCitationDeleted(ctx, e, branchID)
	case domain.MediaCreated:
		return p.projectMediaCreated(ctx, e, version, branchID)
	case domain.MediaUpdated:
		return p.projectMediaUpdated(ctx, e, version, branchID)
	case domain.MediaContentAttached:
		return p.projectMediaContentAttached(ctx, e, version, branchID)
	case domain.MediaThumbnailRegenerated:
		return p.projectMediaThumbnailRegenerated(ctx, e, version, branchID)
	case domain.MediaDeleted:
		return p.projectMediaDeleted(ctx, e, branchID)
	case domain.MediaRestored:
		return p.projectMediaRestored(ctx, e, version, branchID)
	// The restores (ADR-019 §2): one that carries nothing beyond the record's
	// created event is projected as that event.
	case domain.PersonRestored:
		return p.projectPersonRestored(ctx, e, version, branchID)
	case domain.FamilyRestored:
		return p.projectFamilyRestored(ctx, e, version, branchID)
	case domain.SourceRestored:
		return p.projectSourceCreated(ctx, e.SourceCreated, version, branchID)
	case domain.CitationRestored:
		return p.projectCitationCreated(ctx, e.CitationCreated, version, branchID)
	case domain.MediaTagRestored:
		return p.projectMediaTagCreated(ctx, e.MediaTagCreated, version, branchID)
	case domain.LifeEventRestored:
		return p.projectLifeEventCreated(ctx, e.LifeEventCreated, version, branchID)
	case domain.AttributeRestored:
		return p.projectAttributeCreated(ctx, e.AttributeCreated, version, branchID)
	case domain.NoteRestored:
		return p.projectNoteCreated(ctx, e.NoteCreated, version, branchID)
	case domain.AssociationRestored:
		return p.projectAssociationCreated(ctx, e.AssociationCreated, version, branchID)
	case domain.EvidenceAnalysisRestored:
		return p.projectEvidenceAnalysisCreated(ctx, e.EvidenceAnalysisCreated, version, branchID)
	case domain.EvidenceConflictRestored:
		return p.projectEvidenceConflictRestored(ctx, e, version, branchID)
	case domain.ResearchLogRestored:
		return p.projectResearchLogCreated(ctx, e.ResearchLogCreated, version, branchID)
	case domain.ProofSummaryRestored:
		return p.projectProofSummaryCreated(ctx, e.ProofSummaryCreated, version, branchID)
	case domain.MediaTagCreated:
		return p.projectMediaTagCreated(ctx, e, version, branchID)
	case domain.MediaTagUpdated:
		return p.projectMediaTagUpdated(ctx, e, version, branchID)
	case domain.MediaTagDeleted:
		return p.projectMediaTagDeleted(ctx, e, branchID)
	case domain.LifeEventCreated:
		return p.projectLifeEventCreated(ctx, e, version, branchID)
	case domain.LifeEventUpdated:
		return p.projectLifeEventUpdated(ctx, e, version, branchID)
	case domain.LifeEventDeleted:
		return p.projectLifeEventDeleted(ctx, e, branchID)
	case domain.AttributeCreated:
		return p.projectAttributeCreated(ctx, e, version, branchID)
	case domain.AttributeUpdated:
		return p.projectAttributeUpdated(ctx, e, version, branchID)
	case domain.AttributeDeleted:
		return p.projectAttributeDeleted(ctx, e, branchID)
	case domain.RepositoryCreated:
		return p.projectRepositoryCreated(ctx, e, version)
	case domain.RepositoryUpdated:
		return p.projectRepositoryUpdated(ctx, e, version)
	case domain.RepositoryDeleted:
		return p.projectRepositoryDeleted(ctx, e)
	case domain.NameAdded:
		return p.projectNameAdded(ctx, e, version, branchID)
	case domain.NameUpdated:
		return p.projectNameUpdated(ctx, e, version, branchID)
	case domain.NameRemoved:
		return p.projectNameRemoved(ctx, e, version, branchID)
	case domain.PersonMerged:
		return p.projectPersonMerged(ctx, e, version, branchID)
	case domain.NoteCreated:
		return p.projectNoteCreated(ctx, e, version, branchID)
	case domain.NoteUpdated:
		return p.projectNoteUpdated(ctx, e, version, branchID)
	case domain.NoteDeleted:
		return p.projectNoteDeleted(ctx, e, branchID)
	case domain.SubmitterCreated:
		return p.projectSubmitterCreated(ctx, e, version)
	case domain.SubmitterUpdated:
		return p.projectSubmitterUpdated(ctx, e, version)
	case domain.SubmitterDeleted:
		return p.projectSubmitterDeleted(ctx, e)
	case domain.AssociationCreated:
		return p.projectAssociationCreated(ctx, e, version, branchID)
	case domain.AssociationUpdated:
		return p.projectAssociationUpdated(ctx, e, version, branchID)
	case domain.AssociationDeleted:
		return p.projectAssociationDeleted(ctx, e, branchID)
	case domain.LDSOrdinanceCreated:
		return p.projectLDSOrdinanceCreated(ctx, e, version, branchID)
	case domain.LDSOrdinanceUpdated:
		return p.projectLDSOrdinanceUpdated(ctx, e, version)
	case domain.LDSOrdinanceDeleted:
		return p.projectLDSOrdinanceDeleted(ctx, e)
	case domain.EvidenceAnalysisCreated:
		return p.projectEvidenceAnalysisCreated(ctx, e, version, branchID)
	case domain.EvidenceAnalysisUpdated:
		return p.projectEvidenceAnalysisUpdated(ctx, e, version, branchID)
	case domain.EvidenceAnalysisDeleted:
		return p.projectEvidenceAnalysisDeleted(ctx, e, branchID)
	case domain.EvidenceConflictDetected:
		return p.projectEvidenceConflictDetected(ctx, e, version, branchID)
	case domain.EvidenceConflictResolved:
		return p.projectEvidenceConflictResolved(ctx, e, version, branchID)
	case domain.EvidenceConflictDeleted:
		return p.readStore.DeleteEvidenceConflict(ctx, branchID, e.ConflictID)
	case domain.ResearchLogCreated:
		return p.projectResearchLogCreated(ctx, e, version, branchID)
	case domain.ResearchLogUpdated:
		return p.projectResearchLogUpdated(ctx, e, version, branchID)
	case domain.ResearchLogDeleted:
		return p.projectResearchLogDeleted(ctx, e, branchID)
	case domain.ProofSummaryCreated:
		return p.projectProofSummaryCreated(ctx, e, version, branchID)
	case domain.ProofSummaryUpdated:
		return p.projectProofSummaryUpdated(ctx, e, version, branchID)
	case domain.ProofSummaryDeleted:
		return p.projectProofSummaryDeleted(ctx, e, branchID)
	case domain.DuplicateDismissed:
		return p.projectDuplicateDismissed(ctx, e, version, branchID)
	case domain.DuplicateRestored:
		return p.readStore.DeleteDuplicateDismissal(ctx, branchID, e.PairID)
	case domain.ImportedValuesBackfilled:
		return p.projectImportedValuesBackfilled(ctx, e, version, branchID)
	case domain.PlaceUpdated:
		return p.projectPlaceUpdated(ctx, e, version)
	case domain.PlaceAliased:
		facts, err := p.readStore.ListPlaceFacts(ctx, domain.MainBranchID)
		if err != nil {
			return err
		}
		return p.projectPlaceAlias(ctx, e.PlaceID, e.Key, e.OccurredAt(), version, func(rows []PlaceAliasReadModel) []PlaceAliasReadModel {
			stated, ok := StatePlaceAlias(rows, e.Key, e.TargetKey)
			if ok && PlaceAliasClosesParentCycle(PlaceParentsByKey(facts), PlaceAliasesByKey(stated), e.TargetKey) {
				stated, ok = rows, false
			}
			if !ok {
				slog.Warn("projection: ignoring a place alias that would close a cycle", "key", e.Key, "target", e.TargetKey)
			}
			return stated
		})
	case domain.PlaceUnaliased:
		return p.projectPlaceAlias(ctx, e.PlaceID, e.Key, e.OccurredAt(), version, func(rows []PlaceAliasReadModel) []PlaceAliasReadModel {
			return DropPlaceAlias(rows, e.Key)
		})
	case domain.PlaceSuggestionDismissed:
		return p.projectPlaceSuggestionDismissed(ctx, e, version)
	case domain.HistoricalEventCreated:
		return p.projectHistoricalEventCreated(ctx, e, version)
	case domain.HistoricalEventUpdated:
		return p.projectHistoricalEventUpdated(ctx, e, version)
	case domain.HistoricalEventDeleted:
		return p.readStore.DeleteHistoricalEvent(ctx, e.HistoricalEventID)
	case domain.BundledHistoricalEventHidden:
		return p.readStore.SetHistoricalEventHidden(ctx, e.EventID, true)
	case domain.BundledHistoricalEventShown:
		return p.readStore.SetHistoricalEventHidden(ctx, e.EventID, false)
	case domain.BrickWallSet:
		return p.projectBrickWall(ctx, e.PersonID, e.Note, e.Since, nil, version, branchID)
	case domain.BrickWallResolved:
		return p.projectBrickWall(ctx, e.PersonID, e.Note, e.Since, &e.ResolvedAt, version, branchID)
	case domain.BrickWallBackfilled:
		return p.projectBrickWall(ctx, e.PersonID, e.Note, e.Since, e.ResolvedAt, version, branchID)
	case domain.BranchCreated:
		return p.projectBranchCreated(ctx, e)
	case domain.BranchUpdated:
		return p.projectBranchUpdated(ctx, e)
	case domain.BranchDeleted:
		return p.projectBranchDeleted(ctx, e)
	case domain.BranchMerged:
		return p.projectBranchMerged(ctx, e)
	case domain.BranchMergeResumed:
		// A decision record on the branch's own stream (#685). The registry
		// already reads "merged" from the claim, and the decisions' effect on
		// main is the replayed events themselves, projected as they are
		// appended — so there is nothing to project. The explicit case keeps
		// PR-004 honest: it is handled, not silently unknown.
		return nil
	case domain.BranchMergeReverted:
		return p.projectBranchMergeReverted(ctx, e)
	case domain.GedcomImported:
		return p.projectGedcomImported(ctx, e)
	case domain.SnapshotCreated:
		return p.projectSnapshotCreated(ctx, e)
	case domain.SnapshotDeleted:
		return p.projectSnapshotDeleted(ctx, e)
	default:
		// Unknown event types are ignored (forward compatibility)
		return nil
	}
}

// projectGedcomImported stores the extension tag URIs the imported file
// declared in its HEAD.SCHMA (#1852), which a GEDCOM 7.0 export declares
// again. They are tree-wide, so main-only, like the import event itself.
func (p *Projector) projectGedcomImported(ctx context.Context, e domain.GedcomImported) error {
	if len(e.SchemaTags) == 0 {
		return nil
	}
	return p.readStore.SaveGedcomSchemaTags(ctx, e.SchemaTags)
}

// projectBranchCreated upserts the branch registry row from the event. The
// registry is event-sourced (ADR-005): the projector derives the Branch from the
// BranchCreated event and writes it via BranchStore.Upsert rather than mirroring
// a direct store write, so a projection rebuild reconstructs the registry.
func (p *Projector) projectBranchCreated(ctx context.Context, e domain.BranchCreated) error {
	if p.branchStore == nil {
		slog.Warn("projection: dropping branch lifecycle event, no BranchStore wired",
			"event", "BranchCreated", "branch_id", e.BranchID)
		return nil
	}
	branch := &domain.Branch{
		ID:           e.BranchID,
		Name:         e.Name,
		Description:  e.Description,
		BasePosition: e.BasePosition,
		Status:       domain.BranchStatusActive,
		CreatedAt:    e.OccurredAt(),
	}
	branch.ApplyResearch(e.Research())
	return p.branchStore.Upsert(ctx, branch)
}

// projectBranchUpdated overwrites the branch's description and research
// record (#835) with the values the event carries. The event holds the full
// post-edit state, so the write is a plain overwrite: replaying the branch's
// events in order rebuilds the same registry row. Status and the merge record
// are untouched — an outcome recorded on a merged branch must not reopen it.
func (p *Projector) projectBranchUpdated(ctx context.Context, e domain.BranchUpdated) error {
	if p.branchStore == nil {
		slog.Warn("projection: dropping branch lifecycle event, no BranchStore wired",
			"event", "BranchUpdated", "branch_id", e.BranchID)
		return nil
	}
	return p.branchStore.UpdateDetails(ctx, e.BranchID, e.Description, e.Research())
}

// projectBranchDeleted archives the branch in the registry and drops the
// branch's copy-on-write overlay rows from the read model (ADR-005): first the
// replay-safe registry close record (status, closed_at, and the outcome and
// reason the close carried, #836), then PurgeBranch to hard-delete the
// branch's rows across the seven slice tables. PurgeBranch is a no-op for the
// mainline, so an archived main (which cannot occur) would never be purged.
func (p *Projector) projectBranchDeleted(ctx context.Context, e domain.BranchDeleted) error {
	if p.branchStore == nil {
		slog.Warn("projection: dropping branch lifecycle event, no BranchStore wired",
			"event", "BranchDeleted", "branch_id", e.BranchID)
		return nil
	}
	if err := p.branchStore.MarkClosed(ctx, e.BranchID, e.OccurredAt(), e.Outcome, e.Reason); err != nil {
		return err
	}
	return p.readStore.PurgeBranch(ctx, domain.BranchID(e.BranchID))
}

// projectBranchMerged records the merge in the registry (terminal state) and
// drops the branch's copy-on-write overlay rows from the read model.
//
// MarkMerged writes status, merge timestamp and note together, so merge history
// is preserved (issue #55). It is the only writer of that record, and replaying
// the event rewrites the same values from the same event, so a projection
// rebuild is a no-op.
//
// The purge is safe because a merged branch's changes now live on main, and
// `?branch=` reads of a terminal branch already 404 with "its isolated view no
// longer exists" (resolveBranchScope in internal/api/branch_handlers.go) —
// purging makes that copy true and reclaims the rows. CompareBranch still works
// on a merged branch because it reads the event log, not the overlay.
func (p *Projector) projectBranchMerged(ctx context.Context, e domain.BranchMerged) error {
	if p.branchStore == nil {
		slog.Warn("projection: dropping branch lifecycle event, no BranchStore wired",
			"event", "BranchMerged", "branch_id", e.BranchID)
		return nil
	}
	if err := p.branchStore.MarkMerged(ctx, e.BranchID, e.OccurredAt(), e.Note); err != nil {
		return err
	}
	return p.readStore.PurgeBranch(ctx, domain.BranchID(e.BranchID))
}

// projectBranchMergeReverted records on the registry that the branch's merge
// was undone (#842). The branch stays merged; the mainline events that undo it
// are projected on their own streams.
func (p *Projector) projectBranchMergeReverted(ctx context.Context, e domain.BranchMergeReverted) error {
	if p.branchStore == nil {
		slog.Warn("projection: dropping branch lifecycle event, no BranchStore wired",
			"event", "BranchMergeReverted", "branch_id", e.BranchID)
		return nil
	}
	return p.branchStore.MarkMergeReverted(ctx, e.BranchID, e.OccurredAt())
}

// projectSnapshotCreated upserts the snapshot registry row from the event. Like
// the branch registry, the snapshot registry is event-sourced (issue #624): the
// projector derives the Snapshot from the SnapshotCreated event rather than
// mirroring a direct store write, so a projection rebuild reconstructs it.
//
// e.Position is the log head captured before this event was appended, so the
// reconstructed snapshot marks the same range it originally did. e.BranchID is
// the branch whose view it marks; an event from before #839 carries none and
// projects as a mainline snapshot.
func (p *Projector) projectSnapshotCreated(ctx context.Context, e domain.SnapshotCreated) error {
	if p.snapshotStore == nil {
		slog.Warn("projection: dropping snapshot lifecycle event, no SnapshotStore wired",
			"event", "SnapshotCreated", "snapshot_id", e.SnapshotID)
		return nil
	}
	snapshot := &domain.Snapshot{
		ID:          e.SnapshotID,
		BranchID:    domain.BranchID(e.BranchID),
		Name:        e.Name,
		Description: e.Description,
		Position:    e.Position,
		CreatedAt:   e.OccurredAt(),
	}
	return p.snapshotStore.Upsert(ctx, snapshot)
}

// projectSnapshotDeleted drops the snapshot registry row. The events the
// snapshot pointed at are untouched — deleting a marker never deletes history
// (ES-002).
//
// A missing row is not an error: replaying SnapshotDeleted after the row is
// already gone must be a no-op for a projection rebuild to be idempotent.
func (p *Projector) projectSnapshotDeleted(ctx context.Context, e domain.SnapshotDeleted) error {
	if p.snapshotStore == nil {
		slog.Warn("projection: dropping snapshot lifecycle event, no SnapshotStore wired",
			"event", "SnapshotDeleted", "snapshot_id", e.SnapshotID)
		return nil
	}
	if err := p.snapshotStore.Delete(ctx, e.SnapshotID); err != nil && !errors.Is(err, ErrSnapshotNotFound) {
		return err
	}
	return nil
}

// PersonReadModelFromCreated builds the initial read-model row for a newly
// created person event at stream version, without setting LivingFacts.
func PersonReadModelFromCreated(e domain.PersonCreated, version int64) *PersonReadModel {
	var birthDateSort, deathDateSort *time.Time
	var birthDateRaw, deathDateRaw string

	if e.BirthDate != nil {
		birthDateRaw = e.BirthDate.Raw
		birthDateSort = SortTime(e.BirthDate)
	}
	if e.DeathDate != nil {
		deathDateRaw = e.DeathDate.Raw
		deathDateSort = SortTime(e.DeathDate)
	}

	return &PersonReadModel{
		ID:               e.PersonID,
		GivenName:        e.GivenName,
		Surname:          e.Surname,
		FullName:         domain.JoinFullName(e.GivenName, e.Surname),
		Gender:           e.Gender,
		BirthDateRaw:     birthDateRaw,
		BirthDateSort:    birthDateSort,
		BirthPlace:       e.BirthPlace,
		DeathDateRaw:     deathDateRaw,
		DeathDateSort:    deathDateSort,
		DeathPlace:       e.DeathPlace,
		BirthPlaceLat:    e.BirthPlaceLat,
		BirthPlaceLong:   e.BirthPlaceLong,
		DeathPlaceLat:    e.DeathPlaceLat,
		DeathPlaceLong:   e.DeathPlaceLong,
		BirthPlaceOrigin: e.BirthPlaceOrigin,
		DeathPlaceOrigin: e.DeathPlaceOrigin,
		Notes:            e.Notes,
		BirthNotes:       e.BirthNotes,
		DeathNotes:       e.DeathNotes,
		BirthTypeDetail:  e.BirthTypeDetail,
		DeathTypeDetail:  e.DeathTypeDetail,
		ResearchStatus:   e.ResearchStatus,
		Restriction:      e.Restriction,
		LivingOverride:   e.LivingOverride,
		GedcomXref:       e.GedcomXref,
		ReferenceNumbers: e.ReferenceNumbers,
		UIDs:             e.UIDs,
		GedcomExtensions: e.GedcomExtensions,
		Version:          version,
		UpdatedAt:        e.OccurredAt(),
	}
}

func (p *Projector) projectPersonCreated(ctx context.Context, e domain.PersonCreated, version int64, branchID domain.BranchID) error {
	person := PersonReadModelFromCreated(e, version)
	// A re-projected PersonCreated (a resumed merge, #685) can find the
	// person's life events already there.
	if err := p.setLivingFacts(ctx, branchID, person); err != nil {
		return err
	}

	return p.saveCreatedPerson(ctx, person, e.ExternalIDs, branchID)
}

// saveCreatedPerson saves the row of a person who has just come to be, by a
// create or a restore, and what is derived from it.
func (p *Projector) saveCreatedPerson(ctx context.Context, person *PersonReadModel, externalIDs []domain.ExternalIdentifier, branchID domain.BranchID) error {
	if err := p.readStore.SavePerson(ctx, branchID, person); err != nil {
		return err
	}
	if err := p.refreshEdgesNamingPartner(ctx, branchID, person.ID); err != nil {
		return err
	}
	if len(externalIDs) == 0 {
		return nil
	}
	return p.replacePersonExternalIDs(ctx, branchID, person.ID, externalIDs)
}

// replacePersonExternalIDs saves a person's whole list of EXIDs.
func (p *Projector) replacePersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, externalIDs []domain.ExternalIdentifier) error {
	return p.readStore.ReplacePersonExternalIDs(ctx, branchID, personID, externalIDRows(externalIDs,
		func(seq int, x domain.ExternalIdentifier) PersonExternalIDReadModel {
			return PersonExternalIDReadModel{PersonID: personID, Sequence: seq, Value: x.Value, Type: x.Type}
		}))
}

// externalIDRows turns a created event's EXIDs into read-model rows, keeping
// their order as the sequence (#1225).
func externalIDRows[T any](ids []domain.ExternalIdentifier, row func(seq int, x domain.ExternalIdentifier) T) []T {
	rows := make([]T, len(ids))
	for i, x := range ids {
		rows[i] = row(i, x)
	}
	return rows
}

func (p *Projector) projectPersonUpdated(ctx context.Context, e domain.PersonUpdated, version int64, branchID domain.BranchID) error {
	person, err := p.readStore.GetPerson(ctx, branchID, e.PersonID)
	if err != nil {
		return err
	}
	if person == nil {
		return nil // Person doesn't exist in read model, skip
	}

	// Apply changes
	nameChanged := false
	oldGender := person.Gender
	for key, value := range e.Changes {
		switch key {
		case "given_name":
			if v, ok := ChangeText(value); ok {
				person.GivenName = v
				person.FullName = domain.JoinFullName(v, person.Surname)
				nameChanged = true
			}
		case "surname":
			if v, ok := ChangeText(value); ok {
				person.Surname = v
				person.FullName = domain.JoinFullName(person.GivenName, v)
				nameChanged = true
			}
		case "gender":
			if v, ok := ChangeText(value); ok {
				person.Gender = domain.Gender(v)
			}
		case "birth_date":
			if v, ok := ChangeText(value); ok {
				person.BirthDateRaw = v
				gd := domain.ParseGenDate(v)
				person.BirthDateSort = SortTime(&gd)
			}
		case "birth_place":
			if v, ok := ChangeText(value); ok {
				person.BirthPlace = v
			}
		case "birth_place_lat":
			if v, ok := changeCoordinate(value); ok {
				person.BirthPlaceLat = v
			}
		case "birth_place_long":
			if v, ok := changeCoordinate(value); ok {
				person.BirthPlaceLong = v
			}
		case "birth_place_origin":
			if v, ok := domain.CoordinateOriginFromChange(value); ok {
				person.BirthPlaceOrigin = v
			}
		case "death_date":
			if v, ok := ChangeText(value); ok {
				person.DeathDateRaw = v
				gd := domain.ParseGenDate(v)
				person.DeathDateSort = SortTime(&gd)
			}
		case "death_place":
			if v, ok := ChangeText(value); ok {
				person.DeathPlace = v
			}
		case "death_place_lat":
			if v, ok := changeCoordinate(value); ok {
				person.DeathPlaceLat = v
			}
		case "death_place_long":
			if v, ok := changeCoordinate(value); ok {
				person.DeathPlaceLong = v
			}
		case "death_place_origin":
			if v, ok := domain.CoordinateOriginFromChange(value); ok {
				person.DeathPlaceOrigin = v
			}
		case "notes":
			if v, ok := ChangeText(value); ok {
				person.Notes = v
			}
		case "birth_notes":
			if v, ok := ChangeText(value); ok {
				person.BirthNotes = v
			}
		case "death_notes":
			if v, ok := ChangeText(value); ok {
				person.DeathNotes = v
			}
		case "research_status":
			if value == nil {
				person.ResearchStatus = "" // cleared (#1359)
			} else if v, ok := value.(string); ok {
				person.ResearchStatus = domain.ParseResearchStatus(v)
			}
		case "restriction":
			if v, ok := ChangeText(value); ok {
				person.Restriction = domain.Restriction(v)
			}
		case "living_override":
			if v, ok := ChangeText(value); ok {
				person.LivingOverride = domain.LivingOverride(v)
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "PersonUpdated", "key", key)
		}
	}

	person.Version = version
	person.UpdatedAt = e.OccurredAt()
	if err := p.setLivingFacts(ctx, branchID, person); err != nil {
		return err
	}

	// Name side effects run before SavePerson records the version (see
	// projectPersonCreated).
	if nameChanged {
		if err := p.syncPrimaryNameFromPerson(ctx, branchID, person, e.OccurredAt()); err != nil {
			return err
		}
	}
	if err := p.readStore.SavePerson(ctx, branchID, person); err != nil {
		return err
	}
	if person.Gender != oldGender {
		return p.refreshEdgesNamingPartner(ctx, branchID, e.PersonID)
	}
	return nil
}

// projectPersonDeleted removes the person and, under ADR-015 §2, the tags on
// the photos they own (deleted with them), then leaves every other tag naming
// them an unknown face.
func (p *Projector) projectPersonDeleted(ctx context.Context, e domain.PersonDeleted, branchID domain.BranchID) error {
	if err := p.deleteOwnerPhotoTags(ctx, branchID, "person", e.PersonID); err != nil {
		return err
	}
	if err := p.relinkPersonTags(ctx, branchID, e.PersonID, nil); err != nil {
		return err
	}
	return p.readStore.DeletePerson(ctx, branchID, e.PersonID)
}

func (p *Projector) projectFamilyCreated(ctx context.Context, e domain.FamilyCreated, version int64, branchID domain.BranchID) error {
	return p.saveCreatedFamily(ctx, familyReadModelFromCreated(e, version), e.ExternalIDs, branchID)
}

// familyReadModelFromCreated is the row a FamilyCreated makes, childless.
func familyReadModelFromCreated(e domain.FamilyCreated, version int64) *FamilyReadModel {
	var marriageDateSort *time.Time
	var marriageDateRaw string

	if e.MarriageDate != nil {
		marriageDateRaw = e.MarriageDate.Raw
		marriageDateSort = SortTime(e.MarriageDate)
	}

	// Partner names are not stored; reads resolve them from the persons (#1207).
	return &FamilyReadModel{
		ID:                  e.FamilyID,
		Partner1ID:          e.Partner1ID,
		Partner2ID:          e.Partner2ID,
		RelationshipType:    e.RelationshipType,
		MarriageDateRaw:     marriageDateRaw,
		MarriageDateSort:    marriageDateSort,
		MarriagePlace:       e.MarriagePlace,
		MarriagePlaceLat:    e.MarriagePlaceLat,
		MarriagePlaceLong:   e.MarriagePlaceLong,
		MarriagePlaceOrigin: e.MarriagePlaceOrigin,
		MarriageNotes:       e.MarriageNotes,
		MarriageTypeDetail:  e.MarriageTypeDetail,
		Notes:               e.Notes,
		Restriction:         e.Restriction,
		GedcomXref:          e.GedcomXref,
		ReferenceNumbers:    e.ReferenceNumbers,
		UIDs:                e.UIDs,
		GedcomExtensions:    e.GedcomExtensions,
		ChildCount:          0,
		Version:             version,
		UpdatedAt:           e.OccurredAt(),
	}
}

// saveCreatedFamily saves the row of a family that has just come to be, by a
// create or a restore, and its external identifiers.
func (p *Projector) saveCreatedFamily(ctx context.Context, family *FamilyReadModel, externalIDs []domain.ExternalIdentifier, branchID domain.BranchID) error {
	if err := p.readStore.SaveFamily(ctx, branchID, family); err != nil {
		return err
	}
	if len(externalIDs) == 0 {
		return nil
	}
	return p.readStore.ReplaceFamilyExternalIDs(ctx, branchID, family.ID, externalIDRows(externalIDs,
		func(seq int, x domain.ExternalIdentifier) FamilyExternalIDReadModel {
			return FamilyExternalIDReadModel{FamilyID: family.ID, Sequence: seq, Value: x.Value, Type: x.Type}
		}))
}

func (p *Projector) projectFamilyUpdated(ctx context.Context, e domain.FamilyUpdated, version int64, branchID domain.BranchID) error {
	family, err := p.readStore.GetFamily(ctx, branchID, e.FamilyID)
	if err != nil {
		return err
	}
	if family == nil {
		return nil // Family doesn't exist in read model, skip
	}

	oldPartner1, oldPartner2 := family.Partner1ID, family.Partner2ID
	partnersChanged := false

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "partner1_id", "partner2_id":
			partnersChanged = true
		}
		switch key {
		case "partner1_id":
			family.Partner1ID = parseOptionalUUID(value)
		case "partner2_id":
			family.Partner2ID = parseOptionalUUID(value)
		case "relationship_type":
			if v, ok := value.(domain.RelationType); ok {
				family.RelationshipType = v
			} else if v, ok := ChangeText(value); ok {
				family.RelationshipType = domain.RelationType(v)
			}
		case "marriage_date":
			raw, ok := genDateChange(value)
			if !ok {
				return fmt.Errorf("family %s change %q: unsupported value %v (%T)", e.FamilyID, key, value, value)
			}
			family.MarriageDateRaw = raw
			family.MarriageDateSort = nil
			if raw != "" {
				gd := domain.ParseGenDate(raw)
				family.MarriageDateSort = SortTime(&gd)
			}
		case "marriage_place":
			if v, ok := ChangeText(value); ok {
				family.MarriagePlace = v
			}
		case "marriage_place_lat":
			if v, ok := changeCoordinate(value); ok {
				family.MarriagePlaceLat = v
			}
		case "marriage_place_long":
			if v, ok := changeCoordinate(value); ok {
				family.MarriagePlaceLong = v
			}
		case "marriage_place_origin":
			if v, ok := domain.CoordinateOriginFromChange(value); ok {
				family.MarriagePlaceOrigin = v
			}
		case "restriction":
			if v, ok := ChangeText(value); ok {
				family.Restriction = domain.Restriction(v)
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "FamilyUpdated", "key", key)
		}
	}

	family.Version = version
	family.UpdatedAt = e.OccurredAt()

	if err := p.readStore.SaveFamily(ctx, branchID, family); err != nil {
		return err
	}
	if partnersChanged {
		return p.refreshChildPedigreeEdges(ctx, branchID, family, oldPartner1, oldPartner2)
	}
	return nil
}

// parseOptionalUUID coerces a change-map value into an optional UUID. Values may
// arrive as a string (the JSON-decoded form after event replay), a uuid.UUID, or a
// *uuid.UUID (freshly built in-memory). A nil, empty, or unparseable value yields
// nil, which clears the link.
func parseOptionalUUID(value any) *uuid.UUID {
	switch v := value.(type) {
	case nil:
		return nil
	case *uuid.UUID:
		return v
	case uuid.UUID:
		id := v
		return &id
	case string:
		if v == "" {
			return nil
		}
		id, err := uuid.Parse(v)
		if err != nil {
			return nil
		}
		return &id
	default:
		return nil
	}
}

// genDateChange reads a date change value as its raw text. The canonical form
// is the raw string (nil or "" clears the date), which is what UpdateFamily and
// the rollback service write. FamilyUpdated events stored before issue #848
// carry the date as a serialized domain.GenDate object instead; that decodes to
// a map here and is read through its raw text (or its formatted parts), so an
// existing log still replays to the date it recorded.
func genDateChange(value any) (string, bool) {
	switch v := value.(type) {
	case nil:
		return "", true
	case string:
		return v, true
	case *domain.GenDate:
		if v == nil {
			return "", true
		}
		return v.String(), true
	case domain.GenDate:
		return v.String(), true
	case map[string]any:
		var gd domain.GenDate
		if err := decodeChangeValue(v, &gd); err != nil {
			return "", false
		}
		return gd.String(), true
	default:
		return "", false
	}
}

func (p *Projector) projectChildLinked(ctx context.Context, e domain.ChildLinkedToFamily, version int64, branchID domain.BranchID) error {
	fc := &FamilyChildReadModel{
		FamilyID:         e.FamilyID,
		PersonID:         e.PersonID,
		RelationshipType: e.RelationshipType,
		Sequence:         e.Sequence,
		PedigreePhrase:   e.PedigreePhrase,
		Notes:            e.Notes,
		GedcomExtensions: e.GedcomExtensions,
	}

	if err := p.readStore.SaveFamilyChild(ctx, branchID, fc); err != nil {
		return err
	}

	// Update pedigree edge for child. A child of several families has one
	// edge, from the first linked family that names a parent (#1848): an
	// edge that already names one is kept.
	family, err := p.readStore.GetFamily(ctx, branchID, e.FamilyID)
	if err != nil {
		return err
	}
	if family != nil {
		if err := p.fillPedigreeEdge(ctx, branchID, e.PersonID, family); err != nil {
			return err
		}
		return p.saveFamilyAfterChildChange(ctx, branchID, family, version, e.OccurredAt())
	}

	return nil
}

// childLink returns the link of a child known to be in the family.
func (p *Projector) childLink(ctx context.Context, branchID domain.BranchID, familyID, childID uuid.UUID) (*FamilyChildReadModel, error) {
	children, err := p.readStore.GetFamilyChildren(ctx, branchID, familyID)
	if err != nil {
		return nil, fmt.Errorf("fetch children of family %s: %w", familyID, err)
	}
	for i := range children {
		if children[i].PersonID == childID {
			return &children[i], nil
		}
	}
	return nil, fmt.Errorf("family %s has no link to child %s", familyID, childID)
}

// fillPedigreeEdge gives a child linked to family an edge naming its partners,
// unless the child's edge already names a parent.
func (p *Projector) fillPedigreeEdge(ctx context.Context, branchID domain.BranchID, childID uuid.UUID, family *FamilyReadModel) error {
	edge, err := p.readStore.GetPedigreeEdge(ctx, branchID, childID)
	if err != nil {
		return err
	}
	if edge != nil && (edge.FatherID != nil || edge.MotherID != nil) {
		return nil
	}
	return p.savePedigreeEdgeFromFamily(ctx, branchID, childID, family)
}

// releasePedigreeEdge re-derives the pedigree edge of a child leaving family,
// whose child link is already gone. An edge naming a parent outside the
// family's partners came from another family and is kept; otherwise the edge
// is taken from the families the child is still in, in GetChildFamilies
// order: the first that names a partner, else the first; with none left it is
// removed (#1848).
func (p *Projector) releasePedigreeEdge(ctx context.Context, branchID domain.BranchID, childID uuid.UUID, family *FamilyReadModel) error {
	if family != nil {
		edge, err := p.readStore.GetPedigreeEdge(ctx, branchID, childID)
		if err != nil {
			return err
		}
		isPartner := func(id *uuid.UUID) bool {
			return id == nil ||
				(family.Partner1ID != nil && *id == *family.Partner1ID) ||
				(family.Partner2ID != nil && *id == *family.Partner2ID)
		}
		if edge != nil && (!isPartner(edge.FatherID) || !isPartner(edge.MotherID)) {
			return nil
		}
	}
	if err := p.readStore.DeletePedigreeEdge(ctx, branchID, childID); err != nil {
		return err
	}
	others, err := p.readStore.GetChildFamilies(ctx, branchID, childID)
	if err != nil || len(others) == 0 {
		return err
	}
	other := &others[0]
	for i := range others {
		if others[i].Partner1ID != nil || others[i].Partner2ID != nil {
			other = &others[i]
			break
		}
	}
	return p.savePedigreeEdgeFromFamily(ctx, branchID, childID, other)
}

// savePedigreeEdgeFromFamily writes the child's pedigree edge (father/mother)
// from the family's current partners. A male partner is the father and a
// female partner the mother; a partner of unknown gender (#1082), or the
// second partner of a same-gender couple (#1230), takes whichever slot the
// other partner leaves free.
func (p *Projector) savePedigreeEdgeFromFamily(ctx context.Context, branchID domain.BranchID, childID uuid.UUID, family *FamilyReadModel) error {
	edge := &PedigreeEdge{PersonID: childID}
	var undetermined []*PersonReadModel
	for _, partnerID := range []*uuid.UUID{family.Partner1ID, family.Partner2ID} {
		if partnerID == nil {
			continue
		}
		partner, err := p.readStore.GetPerson(ctx, branchID, *partnerID)
		if err != nil {
			return err
		}
		if partner == nil {
			continue
		}
		if !fillGenderParentSlot(edge, partner) {
			undetermined = append(undetermined, partner)
		}
	}
	for _, partner := range undetermined {
		fillFreeParentSlot(edge, partner)
	}
	return p.readStore.SavePedigreeEdge(ctx, branchID, edge)
}

func setEdgeFather(edge *PedigreeEdge, father *PersonReadModel) {
	edge.FatherID = &father.ID
}

func setEdgeMother(edge *PedigreeEdge, mother *PersonReadModel) {
	edge.MotherID = &mother.ID
}

// fillGenderParentSlot records a male parent as the edge's father or a female
// parent as its mother, and reports whether that slot was free. A parent of
// unknown gender is never recorded here.
func fillGenderParentSlot(edge *PedigreeEdge, parent *PersonReadModel) bool {
	switch {
	case parent.Gender == domain.GenderMale && edge.FatherID == nil:
		setEdgeFather(edge, parent)
	case parent.Gender == domain.GenderFemale && edge.MotherID == nil:
		setEdgeMother(edge, parent)
	default:
		return false
	}
	return true
}

// fillFreeParentSlot records a parent whose gender's slot is unavailable in
// the edge's free slot, the mother's first, and reports whether one was free.
func fillFreeParentSlot(edge *PedigreeEdge, parent *PersonReadModel) bool {
	switch {
	case edge.MotherID == nil:
		setEdgeMother(edge, parent)
	case edge.FatherID == nil:
		setEdgeFather(edge, parent)
	default:
		return false
	}
	return true
}

// refreshChildPedigreeEdges re-derives the pedigree edge of every child of a
// family whose partners changed, so the pedigree, Ahnentafel and group sheet
// stop naming a removed or swapped partner as the child's parent. A child can
// belong to several families but has one edge; an edge that names a parent
// outside this family's previous partners came from another family and is
// left alone.
func (p *Projector) refreshChildPedigreeEdges(ctx context.Context, branchID domain.BranchID, family *FamilyReadModel, oldPartner1, oldPartner2 *uuid.UUID) error {
	children, err := p.readStore.GetFamilyChildren(ctx, branchID, family.ID)
	if err != nil {
		return err
	}
	wasPartner := func(id *uuid.UUID) bool {
		return id == nil ||
			(oldPartner1 != nil && *id == *oldPartner1) ||
			(oldPartner2 != nil && *id == *oldPartner2)
	}
	for _, child := range children {
		edge, err := p.readStore.GetPedigreeEdge(ctx, branchID, child.PersonID)
		if err != nil {
			return err
		}
		if edge != nil && (!wasPartner(edge.FatherID) || !wasPartner(edge.MotherID)) {
			continue
		}
		if err := p.savePedigreeEdgeFromFamily(ctx, branchID, child.PersonID, family); err != nil {
			return err
		}
	}
	return nil
}

// refreshEdgesNamingPartner re-derives the child edges of every family that
// names a person as a partner. It runs when the person is created (#1259): a
// family can project before its partner exists, as when a merge replays a
// family stream re-partnered to a person the branch created later, so its
// children's edges skipped that partner. A person created in log order is
// partner of no family yet, and the lookup finds nothing. It also runs when
// the person's gender changes (#1263), since gender decides which side of the
// child's pedigree the partner takes.
func (p *Projector) refreshEdgesNamingPartner(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error {
	families, err := p.readStore.GetFamiliesForPersons(ctx, branchID, []uuid.UUID{personID})
	if err != nil {
		return err
	}
	for i := range families {
		family := &families[i]
		if err := p.refreshChildPedigreeEdges(ctx, branchID, family, family.Partner1ID, family.Partner2ID); err != nil {
			return err
		}
	}
	return nil
}

// saveFamilyAfterChildChange records a child link or unlink on the family row.
//
// Both values are set absolutely rather than stepped, so projecting the same
// event twice — a merge resume re-projecting a stream from the log (#685) while
// a concurrent resume or a mainline write does the same — converges on the
// right row instead of drifting: the child count is the number of child rows
// the family now has, and the version is the event's own, never lowered by an
// event projected late.
func (p *Projector) saveFamilyAfterChildChange(ctx context.Context, branchID domain.BranchID, family *FamilyReadModel, version int64, at time.Time) error {
	children, err := p.readStore.GetFamilyChildren(ctx, branchID, family.ID)
	if err != nil {
		return err
	}
	family.ChildCount = len(children)
	if version > family.Version {
		family.Version = version
	}
	family.UpdatedAt = at
	return p.readStore.SaveFamily(ctx, branchID, family)
}

func (p *Projector) projectChildUnlinked(ctx context.Context, e domain.ChildUnlinkedFromFamily, version int64, branchID domain.BranchID) error {
	if err := p.readStore.DeleteFamilyChild(ctx, branchID, e.FamilyID, e.PersonID); err != nil {
		return err
	}

	family, err := p.readStore.GetFamily(ctx, branchID, e.FamilyID)
	if err != nil {
		return err
	}
	if err := p.releasePedigreeEdge(ctx, branchID, e.PersonID, family); err != nil {
		return err
	}
	if family != nil {
		return p.saveFamilyAfterChildChange(ctx, branchID, family, version, e.OccurredAt())
	}

	return nil
}

func (p *Projector) projectFamilyDeleted(ctx context.Context, e domain.FamilyDeleted, branchID domain.BranchID) error {
	// Delete all children first
	children, err := p.readStore.GetFamilyChildren(ctx, branchID, e.FamilyID)
	if err != nil {
		return err
	}
	family, err := p.readStore.GetFamily(ctx, branchID, e.FamilyID)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := p.readStore.DeleteFamilyChild(ctx, branchID, e.FamilyID, child.PersonID); err != nil {
			return err
		}
		if err := p.releasePedigreeEdge(ctx, branchID, child.PersonID, family); err != nil {
			return err
		}
	}
	if err := p.deleteOwnerPhotoTags(ctx, branchID, "family", e.FamilyID); err != nil {
		return err
	}

	return p.readStore.DeleteFamily(ctx, branchID, e.FamilyID)
}

func (p *Projector) projectSourceCreated(ctx context.Context, e domain.SourceCreated, version int64, branchID domain.BranchID) error {
	var publishDateSort *time.Time
	var publishDateRaw string

	if e.PublishDate != nil {
		publishDateRaw = e.PublishDate.Raw
		publishDateSort = SortTime(e.PublishDate)
	}

	source := &SourceReadModel{
		ID:              e.SourceID,
		SourceType:      e.SourceType,
		Title:           e.Title,
		Author:          e.Author,
		Publisher:       e.Publisher,
		PublishDateRaw:  publishDateRaw,
		PublishDateSort: publishDateSort,
		URL:             e.URL,
		RepositoryID:    e.RepositoryID,
		RepositoryName:  e.RepositoryName,
		CollectionName:  e.CollectionName,
		CallNumber:      e.CallNumber,
		Notes:           e.Notes,
		GedcomXref:      e.GedcomXref,
		Restriction:     e.Restriction,
		CitationCount:   0,
		Version:         version,
		UpdatedAt:       e.OccurredAt(),
	}

	if err := p.readStore.SaveSource(ctx, branchID, source); err != nil {
		return err
	}
	if len(e.ExternalIDs) == 0 {
		return nil
	}
	return p.readStore.ReplaceSourceExternalIDs(ctx, branchID, e.SourceID, externalIDRows(e.ExternalIDs,
		func(seq int, x domain.ExternalIdentifier) SourceExternalIDReadModel {
			return SourceExternalIDReadModel{SourceID: e.SourceID, Sequence: seq, Value: x.Value, Type: x.Type}
		}))
}

func (p *Projector) projectSourceUpdated(ctx context.Context, e domain.SourceUpdated, version int64, branchID domain.BranchID) error {
	source, err := p.readStore.GetSource(ctx, branchID, e.SourceID)
	if err != nil {
		return err
	}
	if source == nil {
		return nil // Source doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "source_type":
			if v, ok := value.(string); ok {
				source.SourceType = domain.SourceType(v)
			}
		case "title":
			if v, ok := value.(string); ok {
				source.Title = v
			}
		case "author":
			if v, ok := ChangeText(value); ok {
				source.Author = v
			}
		case "publisher":
			if v, ok := ChangeText(value); ok {
				source.Publisher = v
			}
		case "publish_date":
			if v, ok := ChangeText(value); ok {
				source.PublishDateRaw = v
				gd := domain.ParseGenDate(v)
				source.PublishDateSort = SortTime(&gd)
			}
		case "url":
			if v, ok := ChangeText(value); ok {
				source.URL = v
			}
		case "repository_id":
			source.RepositoryID = parseOptionalUUID(value)
		case "repository_name":
			if v, ok := ChangeText(value); ok {
				source.RepositoryName = v
			}
		case "collection_name":
			if v, ok := ChangeText(value); ok {
				source.CollectionName = v
			}
		case "call_number":
			if v, ok := ChangeText(value); ok {
				source.CallNumber = v
			}
		case "notes":
			if v, ok := ChangeText(value); ok {
				source.Notes = v
			}
		case "restriction":
			if v, ok := ChangeText(value); ok {
				source.Restriction = domain.Restriction(v)
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "SourceUpdated", "key", key)
		}
	}

	source.Version = version
	source.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveSource(ctx, branchID, source)
}

func (p *Projector) projectSourceDeleted(ctx context.Context, e domain.SourceDeleted, branchID domain.BranchID) error {
	if err := p.deleteOwnerPhotoTags(ctx, branchID, "source", e.SourceID); err != nil {
		return err
	}
	return p.readStore.DeleteSource(ctx, branchID, e.SourceID)
}

// projectCitationCreated saves the citation on branchID and bumps its source's
// citation count there. The denormalized source title is resolved through the
// SAME branch (#758): a citation created on a branch that retitled its source
// carries the branch's title, not main's.
func (p *Projector) projectCitationCreated(ctx context.Context, e domain.CitationCreated, version int64, branchID domain.BranchID) error {
	source, err := p.readStore.GetSource(ctx, branchID, e.SourceID)
	if err != nil {
		return fmt.Errorf("resolve source %s for citation %s: %w", e.SourceID, e.CitationID, err)
	}
	var sourceTitle string
	if source != nil {
		sourceTitle = source.Title
	}

	var fieldsJSON string
	if len(e.Fields) > 0 {
		b, err := json.Marshal(e.Fields)
		if err != nil {
			return fmt.Errorf("marshal citation %s fields: %w", e.CitationID, err)
		}
		fieldsJSON = string(b)
	}

	citation := &CitationReadModel{
		ID:            e.CitationID,
		SourceID:      e.SourceID,
		SourceTitle:   sourceTitle,
		FactType:      e.FactType,
		FactOwnerID:   e.FactOwnerID,
		FactID:        e.FactID,
		Page:          e.Page,
		Volume:        e.Volume,
		SourceQuality: e.SourceQuality,
		InformantType: e.InformantType,
		EvidenceType:  e.EvidenceType,
		QuotedText:    e.QuotedText,
		EntryDate:     e.EntryDate,
		Analysis:      e.Analysis,
		TemplateID:    e.TemplateID,
		FieldsJSON:    fieldsJSON,
		GedcomXref:    e.GedcomXref,
		Restriction:   e.Restriction,
		Version:       version,
		CreatedAt:     e.OccurredAt(),
		// Set only by an import (#1858).
		GedcomExtensions: e.GedcomExtensions,
	}

	if err := p.readStore.SaveCitation(ctx, branchID, citation); err != nil {
		return err
	}
	if len(e.ExternalIDs) > 0 {
		if err := p.readStore.ReplaceCitationExternalIDs(ctx, branchID, e.CitationID, externalIDRows(e.ExternalIDs,
			func(seq int, x domain.ExternalIdentifier) CitationExternalIDReadModel {
				return CitationExternalIDReadModel{CitationID: e.CitationID, Sequence: seq, Value: x.Value, Type: x.Type}
			})); err != nil {
			return err
		}
	}

	// Increment citation count on the source, on the same branch.
	if source != nil && p.citationCounts != nil {
		key := citationCountKey{branchID, e.SourceID}
		p.citationCounts[key] = citationTally{n: p.citationCounts[key].n + 1, at: e.OccurredAt()}
		return nil
	}
	if source != nil {
		source.CitationCount++
		source.UpdatedAt = e.OccurredAt()
		return p.readStore.SaveSource(ctx, branchID, source)
	}

	return nil
}

// projectCitationUpdated applies a citation's changes on branchID. A change of
// source moves one citation count from the old source to the new one and
// re-denormalizes the new source's title, all resolved through the same branch.
func (p *Projector) projectCitationUpdated(ctx context.Context, e domain.CitationUpdated, version int64, branchID domain.BranchID) error {
	citation, err := p.readStore.GetCitation(ctx, branchID, e.CitationID)
	if err != nil {
		return err
	}
	if citation == nil {
		return nil // Citation doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "source_id":
			if v, ok := value.(string); ok {
				if newSourceID, err := uuid.Parse(v); err == nil && citation.SourceID != newSourceID {
					if err := p.moveCitationSource(ctx, branchID, citation, newSourceID); err != nil {
						return err
					}
				}
			}
		case "fact_type":
			if v, ok := value.(string); ok {
				citation.FactType = domain.FactType(v)
			}
		case "fact_owner_id":
			if v, ok := value.(string); ok {
				if id, err := uuid.Parse(v); err == nil {
					citation.FactOwnerID = id
				}
			}
		case "fact_id":
			// A nil value unlinks the citation from its life event or
			// attribute (#1294).
			citation.FactID = nil
			if v, ok := value.(string); ok {
				if id, err := uuid.Parse(v); err == nil {
					citation.FactID = &id
				}
			}
		case "page":
			if v, ok := ChangeText(value); ok {
				citation.Page = v
			}
		case "volume":
			if v, ok := ChangeText(value); ok {
				citation.Volume = v
			}
		case "source_quality":
			if v, ok := ChangeText(value); ok {
				citation.SourceQuality = domain.SourceQuality(v)
			}
		case "informant_type":
			if v, ok := ChangeText(value); ok {
				citation.InformantType = domain.InformantType(v)
			}
		case "evidence_type":
			if v, ok := ChangeText(value); ok {
				citation.EvidenceType = domain.EvidenceType(v)
			}
		case "quoted_text":
			if v, ok := ChangeText(value); ok {
				citation.QuotedText = v
			}
		case "entry_date":
			if v, ok := ChangeText(value); ok {
				citation.EntryDate = v
			}
		case "analysis":
			if v, ok := ChangeText(value); ok {
				citation.Analysis = v
			}
		case "template_id":
			if v, ok := ChangeText(value); ok {
				citation.TemplateID = v
			}
		case "fields":
			text, err := changeJSON(value)
			if err != nil {
				return fmt.Errorf("marshal citation %s fields: %w", e.CitationID, err)
			}
			citation.FieldsJSON = text
		case "restriction":
			if v, ok := ChangeText(value); ok {
				citation.Restriction = domain.Restriction(v)
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "CitationUpdated", "key", key)
		}
	}

	citation.Version = version
	return p.readStore.SaveCitation(ctx, branchID, citation)
}

// moveCitationSource re-points citation at newSourceID on branchID: the old
// source loses one citation, the new one gains one, and the citation takes the
// new source's title. Both sources are resolved through branchID (#758).
func (p *Projector) moveCitationSource(ctx context.Context, branchID domain.BranchID, citation *CitationReadModel, newSourceID uuid.UUID) error {
	oldSource, err := p.readStore.GetSource(ctx, branchID, citation.SourceID)
	if err != nil {
		return fmt.Errorf("resolve old source %s for citation %s: %w", citation.SourceID, citation.ID, err)
	}
	if oldSource != nil {
		if oldSource.CitationCount > 0 {
			oldSource.CitationCount--
		}
		if err := p.readStore.SaveSource(ctx, branchID, oldSource); err != nil {
			return fmt.Errorf("decrement citation count of source %s: %w", oldSource.ID, err)
		}
	}
	newSource, err := p.readStore.GetSource(ctx, branchID, newSourceID)
	if err != nil {
		return fmt.Errorf("resolve new source %s for citation %s: %w", newSourceID, citation.ID, err)
	}
	if newSource != nil {
		newSource.CitationCount++
		citation.SourceTitle = newSource.Title
		if err := p.readStore.SaveSource(ctx, branchID, newSource); err != nil {
			return fmt.Errorf("increment citation count of source %s: %w", newSource.ID, err)
		}
	}
	citation.SourceID = newSourceID
	return nil
}

func (p *Projector) projectCitationDeleted(ctx context.Context, e domain.CitationDeleted, branchID domain.BranchID) error {
	// Get citation first to update source citation count
	citation, err := p.readStore.GetCitation(ctx, branchID, e.CitationID)
	if err != nil {
		return err
	}
	if citation != nil {
		// Decrement source citation count
		source, err := p.readStore.GetSource(ctx, branchID, citation.SourceID)
		if err != nil {
			return err
		}
		if source != nil {
			if source.CitationCount > 0 {
				source.CitationCount--
			}
			source.UpdatedAt = e.OccurredAt()
			if err := p.readStore.SaveSource(ctx, branchID, source); err != nil {
				return err
			}
		}
	}

	return p.readStore.DeleteCitation(ctx, branchID, e.CitationID)
}

// projectMediaCreated writes the item's origin row on branchID, with its file
// bytes or their hashes (the #759 blob rule on ReadModelStore).
func (p *Projector) projectMediaCreated(ctx context.Context, e domain.MediaCreated, version int64, branchID domain.BranchID) error {
	media := &MediaReadModel{
		ID:            e.MediaID,
		EntityType:    e.EntityType,
		EntityID:      e.EntityID,
		Title:         e.Title,
		Description:   e.Description,
		MimeType:      e.MimeType,
		MediaType:     e.MediaType,
		Filename:      e.Filename,
		FileSize:      e.FileSize,
		FileData:      e.FileData,
		ThumbnailData: e.ThumbnailData,
		ContentHash:   e.ContentHash,
		ThumbnailHash: e.ThumbnailHash,
		GedcomXref:    e.GedcomXref,
		CropLeft:      e.CropLeft,
		CropTop:       e.CropTop,
		CropWidth:     e.CropWidth,
		CropHeight:    e.CropHeight,
		Restriction:   e.Restriction,
		GroupID:       e.GroupID,
		FactType:      e.FactType,
		FactID:        e.FactID,
		CitationID:    e.CitationID,
		MorePlaces:    e.MorePlaces,
		ProfilePhoto:  e.ProfilePhoto,
		ExternalIDs:   e.ExternalIDs,
		Version:       version,
		CreatedAt:     e.OccurredAt(),
		UpdatedAt:     e.OccurredAt(),
		// GEDCOM 7.0 enhanced fields
		Files:        e.Files,
		Format:       e.Format,
		Translations: e.Translations,
	}
	if e.Date != nil {
		media.DateRaw = e.Date.Raw
	}

	return p.readStore.SaveMedia(ctx, branchID, media)
}

// projectMediaUpdated applies a metadata edit on branchID. It reads the item
// WITHOUT its bytes (MediaUpdated never changes them), so the save carries none:
// the origin row keeps its bytes, and a branch shadow row stays metadata-only
// (#759).
func (p *Projector) projectMediaUpdated(ctx context.Context, e domain.MediaUpdated, version int64, branchID domain.BranchID) error {
	media, err := p.readStore.GetMedia(ctx, branchID, e.MediaID)
	if err != nil {
		return err
	}
	if media == nil {
		return nil // Media doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "title":
			if v, ok := ChangeText(value); ok {
				media.Title = v
			}
		case "description":
			if v, ok := ChangeText(value); ok {
				media.Description = v
			}
		case "media_type":
			if v, ok := ChangeText(value); ok {
				media.MediaType = domain.MediaType(v)
			}
		case "crop_left", "crop_top", "crop_width", "crop_height":
			var crop *int
			if value != nil {
				v, ok := changeInt(value)
				if !ok {
					return fmt.Errorf("media %s change %q: unsupported value %v (%T)", e.MediaID, key, value, value)
				}
				crop = &v
			}
			switch key {
			case "crop_left":
				media.CropLeft = crop
			case "crop_top":
				media.CropTop = crop
			case "crop_width":
				media.CropWidth = crop
			default:
				media.CropHeight = crop
			}
		case "files":
			if err := decodeChangeValue(value, &media.Files); err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
		case "format":
			if v, ok := ChangeText(value); ok {
				media.Format = v
			}
		case "translations":
			if err := decodeChangeValue(value, &media.Translations); err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
		case domain.MediaUnplaceFactChange:
			// A life event delete moves the item's places under the event
			// onto the owner's record (#1945), applied to the places as they
			// stand now so a merge replay keeps main's other places. A merge
			// that kept the event (its delete resolved to main) replays this
			// change with the event still there, so the item stays under it;
			// one that replays it before the event's delete appends the move
			// again once the delete is on main (#2067).
			v, _ := value.(string)
			factID, err := uuid.Parse(v)
			if err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
			live, err := p.readStore.GetEvent(ctx, branchID, factID)
			if err != nil {
				return fmt.Errorf("media %s change %q: reading life event %s: %w", e.MediaID, key, factID, err)
			}
			if live == nil {
				unplaceFact(media, factID)
			}
		case domain.MediaAddPlacesChange:
			// A person merge that drops the other item of the group gives
			// this one its places (#2048).
			var places []domain.MediaPlace
			if err := decodeChangeValue(value, &places); err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
			places, err := p.unplaceGoneFacts(ctx, branchID, media.EntityID, places)
			if err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
			if all, added := domain.WithPlaces(media.Places(), places); added {
				media.MorePlaces = all[1:]
			}
		case domain.MediaPlacesChange:
			// A merge revert puts an item's earlier places back (#842).
			var places []domain.MediaPlace
			if err := decodeChangeValue(value, &places); err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
			places, err := p.unplaceGoneFacts(ctx, branchID, media.EntityID, places)
			if err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
			if len(places) == 0 {
				places = []domain.MediaPlace{{}}
			}
			media.FactType, media.FactID, media.CitationID = places[0].FactType, places[0].FactID, places[0].CitationID
			media.MorePlaces = places[1:]
		case "restriction":
			if v, ok := ChangeText(value); ok {
				media.Restriction = domain.Restriction(v)
			}
		case "profile_photo":
			// A rollback to before the mark was set clears it with nil.
			v, _ := value.(bool)
			media.ProfilePhoto = v
		case "group_id":
			// Linking an item that had no group to another owner starts one
			// (#1868).
			v, _ := value.(string)
			group, err := uuid.Parse(v)
			if err != nil {
				return fmt.Errorf("media %s change %q: %w", e.MediaID, key, err)
			}
			media.GroupID = &group
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "MediaUpdated", "key", key)
		}
	}

	media.Version = version
	media.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveMedia(ctx, branchID, media)
}

// projectMediaContentAttached stores the file uploaded into a reference-only
// item (#1504). The command is mainline-only, so this writes the bytes onto
// main's row, the item's origin row; every other field is kept as read.
func (p *Projector) projectMediaContentAttached(ctx context.Context, e domain.MediaContentAttached, version int64, branchID domain.BranchID) error {
	media, err := p.readStore.GetMedia(ctx, branchID, e.MediaID)
	if err != nil {
		return err
	}
	if media == nil {
		return nil // Media doesn't exist in read model, skip
	}

	media.MimeType = e.MimeType
	media.Filename = e.Filename
	media.FileSize = e.FileSize
	media.FileData = e.FileData
	media.ThumbnailData = e.ThumbnailData
	media.ContentHash = e.ContentHash
	media.ThumbnailHash = e.ThumbnailHash
	media.Version = version
	media.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveMedia(ctx, branchID, media)
}

// projectMediaThumbnailRegenerated replaces an item's thumbnail (#2029). It is
// mainline-only, so this writes main's row, the item's origin row. The file is
// kept, as a save without one keeps it, and so is UpdatedAt, since nobody
// edited the item.
func (p *Projector) projectMediaThumbnailRegenerated(ctx context.Context, e domain.MediaThumbnailRegenerated, version int64, branchID domain.BranchID) error {
	media, err := p.readStore.GetMedia(ctx, branchID, e.MediaID)
	if err != nil {
		return err
	}
	if media == nil {
		return nil // Media doesn't exist in read model, skip
	}

	media.ThumbnailData = e.ThumbnailData
	media.ThumbnailHash = e.ThumbnailHash
	media.Version = version

	return p.readStore.SaveMedia(ctx, branchID, media)
}

// changeInt reads an integer change value. A command projects its in-memory
// event, where the value is an int; a merge replay or resume repair projects
// the event decoded from its stored JSON, where the same value arrives as a
// float64 (or json.Number). Both must yield the same read-model row.
func changeInt(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case float64:
		if v != math.Trunc(v) || v > math.MaxInt32 || v < math.MinInt32 {
			return 0, false
		}
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		if err != nil || n > math.MaxInt32 || n < math.MinInt32 {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

// decodeChangeValue fills dst from a structured change value. The value is
// either already dst's type (in-memory event) or its generic JSON form
// ([]any / map[string]any after a stored event is decoded), so it is
// round-tripped through JSON; nil clears dst.
func decodeChangeValue[T any](value any, dst *T) error {
	var zero T
	if value == nil {
		*dst = zero
		return nil
	}
	if v, ok := value.(T); ok {
		*dst = v
		return nil
	}
	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal change value: %w", err)
	}
	decoded := zero
	if err := json.Unmarshal(b, &decoded); err != nil {
		return fmt.Errorf("decode change value: %w", err)
	}
	*dst = decoded
	return nil
}

// changeJSON encodes a structured change value as the JSON text its read model
// stores. nil clears it to the empty text a record created without one has.
func changeJSON(value any) (string, error) {
	if value == nil {
		return "", nil
	}
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// projectMediaDeleted removes the item and the tags on it (ADR-015 §2).
func (p *Projector) projectMediaDeleted(ctx context.Context, e domain.MediaDeleted, branchID domain.BranchID) error {
	if err := p.deletePhotoTags(ctx, branchID, e.MediaID); err != nil {
		return err
	}
	return p.readStore.DeleteMedia(ctx, branchID, e.MediaID)
}

// projectMediaRestored writes back the row of an item a person merge dropped
// (#2077) or its owner's delete took with it (#1613). It has bytes only when
// no item of its media group stores the file, which that item otherwise shows.
// A place under a life event gone since the drop is put on the owner's record,
// as a life event delete moves it (#1945).
func (p *Projector) projectMediaRestored(ctx context.Context, e domain.MediaRestored, version int64, branchID domain.BranchID) error {
	first := domain.MediaPlace{FactType: e.FactType, FactID: e.FactID, CitationID: e.CitationID}
	places, err := p.unplaceGoneFacts(ctx, branchID, e.EntityID, domain.MediaPlaces(first, e.MorePlaces))
	if err != nil {
		return fmt.Errorf("media %s restore: %w", e.MediaID, err)
	}
	item := e.MediaCreated
	item.FactType, item.FactID, item.CitationID = places[0].FactType, places[0].FactID, places[0].CitationID
	item.MorePlaces = nil
	if len(places) > 1 {
		item.MorePlaces = places[1:]
	}
	return p.projectMediaCreated(ctx, item, version, branchID)
}

func (p *Projector) projectLifeEventCreated(ctx context.Context, e domain.LifeEventCreated, version int64, branchID domain.BranchID) error {
	var dateSort *time.Time
	var dateRaw string

	if e.Date != nil {
		dateRaw = e.Date.Raw
		dateSort = SortTime(e.Date)
	}

	// Derive owner type and ID from PersonID/FamilyID
	var ownerType string
	var ownerID uuid.UUID
	if e.PersonID != nil {
		ownerType = "person"
		ownerID = *e.PersonID
	} else if e.FamilyID != nil {
		ownerType = "family"
		ownerID = *e.FamilyID
	}

	event := &EventReadModel{
		ID:                e.EventID,
		OwnerType:         ownerType,
		OwnerID:           ownerID,
		FactType:          e.FactType,
		DateRaw:           dateRaw,
		DateSort:          dateSort,
		Place:             e.Place,
		PlaceLat:          e.PlaceLat,
		PlaceLong:         e.PlaceLong,
		Address:           e.Address,
		Description:       e.Description,
		Cause:             e.Cause,
		Age:               e.Age,
		IsNegated:         e.IsNegated,
		Notes:             e.Notes,
		TypeDetail:        e.TypeDetail,
		HoldsRecordDetail: e.HoldsRecordDetail,
		GedcomExtensions:  e.GedcomExtensions,
		Version:           version,
		CreatedAt:         e.OccurredAt(),
	}

	if err := p.readStore.SaveEvent(ctx, branchID, event); err != nil {
		return err
	}
	if ownerType == "person" && livingFactTypes[e.FactType] {
		return p.refreshLivingFacts(ctx, branchID, ownerID)
	}
	return nil
}

func (p *Projector) projectLifeEventDeleted(ctx context.Context, e domain.LifeEventDeleted, branchID domain.BranchID) error {
	event, err := p.readStore.GetEvent(ctx, branchID, e.EventID)
	if err != nil {
		return err
	}
	if err := p.readStore.DeleteEvent(ctx, branchID, e.EventID); err != nil {
		return err
	}
	if event != nil && event.OwnerType == "person" && livingFactTypes[event.FactType] {
		return p.refreshLivingFacts(ctx, branchID, event.OwnerID)
	}
	return nil
}

// unplaceFact moves media's places under the life event factID onto its
// owner's record (domain.WithoutFactPlace) and reports whether any was.
func unplaceFact(media *MediaReadModel, factID uuid.UUID) bool {
	places, moved := domain.WithoutFactPlace(media.Places(), factID)
	if !moved {
		return false
	}
	media.FactType, media.FactID, media.CitationID = places[0].FactType, places[0].FactID, places[0].CitationID
	media.MorePlaces = nil
	if len(places) > 1 {
		media.MorePlaces = places[1:]
	}
	return true
}

// unplaceGoneFacts returns places, in a new slice, with each one under a fact
// branchID no longer has put onto the owner's record, as a life event delete
// moves it (#1945), and each place kept once (WithoutFactPlace). A person
// merge carries the places as its branch read them (domain.MediaAddPlacesChange),
// so a merge of that branch can replay one under a life event main deleted
// after the fork, which no delete's move reaches (#2048, #2067). A record
// fact (IsRecordFact) under owner's own id names owner's record, which stays;
// one under another id is a life event, such as a death row an import made
// before #1721, and is checked like any other.
func (p *Projector) unplaceGoneFacts(ctx context.Context, branchID domain.BranchID, owner uuid.UUID, places []domain.MediaPlace) ([]domain.MediaPlace, error) {
	out := make([]domain.MediaPlace, 0, len(places))
	for _, place := range places {
		if place.FactID != nil && (!place.FactType.IsRecordFact() || *place.FactID != owner) {
			event, err := p.readStore.GetEvent(ctx, branchID, *place.FactID)
			if err != nil {
				return nil, fmt.Errorf("reading life event %s: %w", *place.FactID, err)
			}
			if event == nil {
				attribute, err := p.readStore.GetAttribute(ctx, branchID, *place.FactID)
				if err != nil {
					return nil, fmt.Errorf("reading attribute %s: %w", *place.FactID, err)
				}
				if attribute == nil {
					place = domain.MediaPlace{}
				}
			}
		}
		if !slices.ContainsFunc(out, place.Equal) {
			out = append(out, place)
		}
	}
	return out, nil
}

// changeCoordinate reads a place coordinate change (#1604): a GEDCOM value,
// or nil (or empty text) for a clear.
func changeCoordinate(value any) (*string, bool) {
	v, ok := ChangeText(value)
	if !ok {
		return nil, false
	}
	if v == "" {
		return nil, true
	}
	return &v, true
}

// ChangeText reads a text change whose clear is nil (a rollback removes a
// field that way): nil is the empty text, a string sets it, and any other
// value is ignored. Readers outside the projector that must agree with it,
// such as the merge's media-group rule, call it too.
func ChangeText(value any) (string, bool) {
	if value == nil {
		return "", true
	}
	v, ok := value.(string)
	return v, ok
}

// setLivingFacts derives person's living-rule inputs (SetLivingFacts) from
// its life events on branchID.
func (p *Projector) setLivingFacts(ctx context.Context, branchID domain.BranchID, person *PersonReadModel) error {
	events, err := p.readStore.ListEventsForPerson(ctx, branchID, person.ID)
	if err != nil {
		return err
	}
	SetLivingFacts(person, events)
	return nil
}

// refreshLivingFacts re-derives a person's living-rule inputs after a change
// to one of its life events, saving the person only when they changed, so an
// unrelated event never writes a branch shadow of the person. A person the
// branch does not see is skipped.
//
// A change on main is refreshed on every research branch too: a branch reads
// main's life events through its overlay, so a branch copy of the person made
// before the change would otherwise keep inputs that disagree with the events
// the branch shows. A branch without a copy reads main's row, already
// refreshed, so its inputs are unchanged and nothing is saved for it. A merged
// or archived branch is skipped: its overlay was purged when it closed, so it
// has no copy to refresh.
func (p *Projector) refreshLivingFacts(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error {
	if err := p.refreshLivingFactsOn(ctx, branchID, personID); err != nil {
		return err
	}
	if !branchID.IsMain() || p.branchStore == nil {
		return nil
	}
	branches, err := p.branchStore.List(ctx)
	if err != nil {
		return fmt.Errorf("list branches for the living rule: %w", err)
	}
	for _, b := range branches {
		if b.Status != domain.BranchStatusActive {
			continue
		}
		if err := p.refreshLivingFactsOn(ctx, domain.BranchID(b.ID), personID); err != nil {
			return fmt.Errorf("refresh the living rule on branch %s: %w", b.ID, err)
		}
	}
	return nil
}

// refreshLivingFactsOn is refreshLivingFacts on one branch.
func (p *Projector) refreshLivingFactsOn(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error {
	person, err := p.readStore.GetPerson(ctx, branchID, personID)
	if err != nil || person == nil {
		return err
	}
	before := person.LivingFacts()
	if err := p.setLivingFacts(ctx, branchID, person); err != nil {
		return err
	}
	after := person.LivingFacts()
	if before.DeathEvidence == after.DeathEvidence && equalTimePtr(before.ReferenceDate, after.ReferenceDate) {
		return nil
	}
	return p.readStore.SavePerson(ctx, branchID, person)
}

func equalTimePtr(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func (p *Projector) projectAttributeCreated(ctx context.Context, e domain.AttributeCreated, version int64, branchID domain.BranchID) error {
	var dateSort *time.Time
	var dateRaw string

	if e.Date != nil {
		dateRaw = e.Date.Raw
		dateSort = SortTime(e.Date)
	}

	attribute := &AttributeReadModel{
		ID:         e.AttributeID,
		PersonID:   e.PersonID,
		FactType:   e.FactType,
		Value:      e.Value,
		DateRaw:    dateRaw,
		DateSort:   dateSort,
		Place:      e.Place,
		PlaceLat:   e.PlaceLat,
		PlaceLong:  e.PlaceLong,
		Notes:      e.Notes,
		TypeDetail: e.TypeDetail,
		Version:    version,
		CreatedAt:  e.OccurredAt(),
		// Set only by an import (#1858).
		GedcomExtensions: e.GedcomExtensions,
	}

	return p.readStore.SaveAttribute(ctx, branchID, attribute)
}

func (p *Projector) projectAttributeDeleted(ctx context.Context, e domain.AttributeDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteAttribute(ctx, branchID, e.AttributeID)
}

func (p *Projector) projectLifeEventUpdated(ctx context.Context, e domain.LifeEventUpdated, version int64, branchID domain.BranchID) error {
	event, err := p.readStore.GetEvent(ctx, branchID, e.EventID)
	if err != nil {
		return err
	}
	if event == nil {
		return nil // Event doesn't exist in read model, skip
	}

	oldFactType := event.FactType
	for key, value := range e.Changes {
		switch key {
		case "fact_type":
			if v, ok := value.(string); ok {
				event.FactType = domain.FactType(v)
			}
		case "date":
			if v, ok := ChangeText(value); ok {
				event.DateRaw = v
				gd := domain.ParseGenDate(v)
				event.DateSort = SortTime(&gd)
			}
		case "place":
			if v, ok := ChangeText(value); ok {
				event.Place = v
			}
		case "address":
			// A map in the stored (and canonicalized live) event; nil clears.
			if err := decodeChangeValue(value, &event.Address); err != nil {
				return fmt.Errorf("life event %s change %q: %w", e.EventID, key, err)
			}
		case "description":
			if v, ok := ChangeText(value); ok {
				event.Description = v
			}
		case "cause":
			if v, ok := ChangeText(value); ok {
				event.Cause = v
			}
		case "age":
			if v, ok := ChangeText(value); ok {
				event.Age = v
			}
		case "is_negated":
			// A rollback to a version that does not state it clears it with nil.
			if v, ok := value.(bool); ok || value == nil {
				event.IsNegated = v
			}
		case "type_detail":
			if v, ok := ChangeText(value); ok {
				event.TypeDetail = v
			}
		case "notes":
			if v, ok := ChangeText(value); ok {
				event.Notes = v
			}
		case "place_lat":
			if v, ok := changeCoordinate(value); ok {
				event.PlaceLat = v
			}
		case "place_long":
			if v, ok := changeCoordinate(value); ok {
				event.PlaceLong = v
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "LifeEventUpdated", "key", key)
		}
	}

	event.Version = version

	if err := p.readStore.SaveEvent(ctx, branchID, event); err != nil {
		return err
	}
	if event.OwnerType == "person" && (livingFactTypes[oldFactType] || livingFactTypes[event.FactType]) {
		return p.refreshLivingFacts(ctx, branchID, event.OwnerID)
	}
	return nil
}

func (p *Projector) projectAttributeUpdated(ctx context.Context, e domain.AttributeUpdated, version int64, branchID domain.BranchID) error {
	attribute, err := p.readStore.GetAttribute(ctx, branchID, e.AttributeID)
	if err != nil {
		return err
	}
	if attribute == nil {
		return nil // Attribute doesn't exist in read model, skip
	}

	for key, value := range e.Changes {
		switch key {
		case "fact_type":
			if v, ok := value.(string); ok {
				attribute.FactType = domain.FactType(v)
			}
		case "value":
			if v, ok := ChangeText(value); ok {
				attribute.Value = v
			}
		case "date":
			if v, ok := ChangeText(value); ok {
				attribute.DateRaw = v
				gd := domain.ParseGenDate(v)
				attribute.DateSort = SortTime(&gd)
			}
		case "place":
			if v, ok := ChangeText(value); ok {
				attribute.Place = v
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "AttributeUpdated", "key", key)
		}
	}

	attribute.Version = version

	return p.readStore.SaveAttribute(ctx, branchID, attribute)
}

func (p *Projector) projectRepositoryCreated(ctx context.Context, e domain.RepositoryCreated, version int64) error {
	// Build a domain.Repository to reuse GetAddress() for mapping the flat
	// address fields into a structured *domain.Address.
	r := &domain.Repository{
		ID:            e.RepositoryID,
		Name:          e.Name,
		StreetAddress: e.StreetAddress,
		City:          e.City,
		State:         e.State,
		PostalCode:    e.PostalCode,
		Country:       e.Country,
		Phone:         e.Phone,
		Email:         e.Email,
		Fax:           e.Fax,
		Website:       e.Website,
		MorePhones:    e.MorePhones,
		MoreEmails:    e.MoreEmails,
		MoreFaxes:     e.MoreFaxes,
		MoreWebsites:  e.MoreWebsites,
		Notes:         e.Notes,
		GedcomXref:    e.GedcomXref,
	}

	repo := &RepositoryReadModel{
		ID:         e.RepositoryID,
		Name:       e.Name,
		Address:    r.GetAddress(),
		Notes:      e.Notes,
		GedcomXref: e.GedcomXref,
		Version:    version,
		UpdatedAt:  e.OccurredAt(),
	}

	if err := p.readStore.SaveRepository(ctx, repo); err != nil {
		return err
	}
	if len(e.ExternalIDs) == 0 {
		return nil
	}
	return p.readStore.ReplaceRepositoryExternalIDs(ctx, e.RepositoryID, externalIDRows(e.ExternalIDs,
		func(seq int, x domain.ExternalIdentifier) RepositoryExternalIDReadModel {
			return RepositoryExternalIDReadModel{RepositoryID: e.RepositoryID, Sequence: seq, Value: x.Value, Type: x.Type}
		}))
}

func (p *Projector) projectRepositoryUpdated(ctx context.Context, e domain.RepositoryUpdated, version int64) error {
	repo, err := p.readStore.GetRepository(ctx, e.RepositoryID)
	if err != nil {
		return err
	}
	if repo == nil {
		return nil // Repository doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "name":
			if v, ok := value.(string); ok {
				repo.Name = v
			}
		case "address":
			// The address arrives as map[string]any (the stored JSON shape,
			// which the live event is canonicalized to), or nil to clear.
			// Mirrors projectLifeEventUpdated.
			if err := decodeChangeValue(value, &repo.Address); err != nil {
				return fmt.Errorf("repository %s change %q: %w", e.RepositoryID, key, err)
			}
		case "notes":
			if v, ok := value.(string); ok {
				repo.Notes = v
			}
		case "gedcom_xref":
			if v, ok := value.(string); ok {
				repo.GedcomXref = v
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "RepositoryUpdated", "key", key)
		}
	}

	repo.Version = version
	repo.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveRepository(ctx, repo)
}

// projectPlaceUpdated applies a place's stated facts to its places row,
// creating the row on the place's first event (there is no PlaceCreated,
// ADR-009 §2). The projector decides (PL-004): a parent that would close a
// cycle in log order is ignored, and the event's other changes still apply. MAIN-ONLY (PL-005): it ignores the branch, and the command
// layer refuses the event on one.
func (p *Projector) projectPlaceUpdated(ctx context.Context, e domain.PlaceUpdated, version int64) error {
	facts, err := p.readStore.GetPlaceFacts(ctx, e.PlaceID)
	if err != nil {
		return err
	}
	if facts == nil {
		facts = &PlaceFactsReadModel{ID: e.PlaceID, Key: e.Key}
	}
	for key, value := range e.Changes {
		switch key {
		case "name":
			if v, ok := ChangeText(value); ok {
				facts.Name = v
			}
		case "latitude":
			if v, ok := changeCoordinate(value); ok {
				facts.Latitude = v
			}
		case "longitude":
			if v, ok := changeCoordinate(value); ok {
				facts.Longitude = v
			}
		case "coordinates_origin":
			if v, ok := domain.CoordinateOriginFromChange(value); ok {
				facts.Origin = v
			}
		case "parent":
			if v, ok := ChangeText(value); ok {
				closes, err := p.placeParentClosesCycle(ctx, e.Key, v)
				if err != nil {
					return err
				}
				if closes {
					slog.Warn("projection: ignoring a place parent that would close a cycle", "key", e.Key, "parent", v)
				} else {
					facts.ParentKey = v
				}
			}
		case "forms":
			if forms, ok := changePlaceForms(value); ok {
				if err := p.readStore.ReplacePlaceForms(ctx, e.PlaceID, forms); err != nil {
					return err
				}
			}
		case "external_ids":
			if ids, ok := changePlaceExternalIDs(value); ok {
				if err := p.readStore.ReplacePlaceExternalIDs(ctx, e.PlaceID, ids); err != nil {
					return err
				}
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "PlaceUpdated", "key", key)
		}
	}
	facts.Version = version
	facts.UpdatedAt = e.OccurredAt()
	return p.readStore.SavePlaceFacts(ctx, facts)
}

// changePlaceForms reads a place's "forms" change (ADR-009 §8): the whole
// set, an object of form by positional key, or nil to clear them all. An
// empty form is no form.
func changePlaceForms(value any) ([]PlaceFormReadModel, bool) {
	if value == nil {
		return nil, true
	}
	byKey, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	forms := make([]PlaceFormReadModel, 0, len(byKey))
	for positional, v := range byKey {
		form, ok := v.(string)
		if !ok {
			return nil, false
		}
		if form != "" {
			forms = append(forms, PlaceFormReadModel{PositionalKey: positional, Form: form})
		}
	}
	slices.SortFunc(forms, func(a, b PlaceFormReadModel) int { return cmp.Compare(a.PositionalKey, b.PositionalKey) })
	return forms, true
}

// changePlaceExternalIDs reads a place's "external_ids" change: the whole
// list in order, each a {value, type} object, or nil to clear them.
func changePlaceExternalIDs(value any) ([]PlaceExternalIDReadModel, bool) {
	if value == nil {
		return nil, true
	}
	list, ok := value.([]any)
	if !ok {
		return nil, false
	}
	ids := make([]PlaceExternalIDReadModel, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		v, _ := m["value"].(string)
		t, _ := m["type"].(string)
		ids = append(ids, PlaceExternalIDReadModel{Value: v, Type: t})
	}
	return ids, true
}

// placeParentClosesCycle reports whether stating parent as the explicit parent
// of the place with key would close a cycle among main's explicit parents and
// aliases (PL-004). Clearing a parent ("") never does.
func (p *Projector) placeParentClosesCycle(ctx context.Context, key, parent string) (bool, error) {
	if parent == "" {
		return false, nil
	}
	facts, err := p.readStore.ListPlaceFacts(ctx, domain.MainBranchID)
	if err != nil {
		return false, err
	}
	aliases, err := p.readStore.ListPlaceAliases(ctx)
	if err != nil {
		return false, err
	}
	return PlaceParentClosesCycle(PlaceParentsByKey(facts), PlaceAliasesByKey(aliases), key, parent), nil
}

// projectPlaceAlias applies an alias event of the place with id and key
// (ADR-009 §3): it moves the place's stream version (movePlaceVersion), then
// rewrites place_aliases as change returns it. The projector decides
// (PL-004): change ignores an alias that would close a cycle, in log order,
// and every resolved key is recomputed, so a rebuild gives the same rows.
// MAIN-ONLY (PL-005).
func (p *Projector) projectPlaceAlias(ctx context.Context, id uuid.UUID, key string, at time.Time, version int64,
	change func([]PlaceAliasReadModel) []PlaceAliasReadModel) error {
	if err := p.movePlaceVersion(ctx, id, key, at, version); err != nil {
		return err
	}
	rows, err := p.readStore.ListPlaceAliases(ctx)
	if err != nil {
		return err
	}
	return p.readStore.ReplacePlaceAliases(ctx, change(rows))
}

// projectPlaceSuggestionDismissed records that two places are not one place
// (#1741): it moves the dismissing place's stream version
// (movePlaceVersion) and saves the pair to place_dismissals. MAIN-ONLY
// (PL-005).
func (p *Projector) projectPlaceSuggestionDismissed(ctx context.Context, e domain.PlaceSuggestionDismissed, version int64) error {
	if err := p.movePlaceVersion(ctx, e.PlaceID, e.Key, e.OccurredAt(), version); err != nil {
		return err
	}
	return p.readStore.SavePlaceDismissal(ctx, NewPlaceDismissal(e.Key, e.OtherKey))
}

// movePlaceVersion sets the version of the place with id and key on its
// places row, creating the row if need be, as PlaceUpdated does, for a place
// event that states no fact.
func (p *Projector) movePlaceVersion(ctx context.Context, id uuid.UUID, key string, at time.Time, version int64) error {
	facts, err := p.readStore.GetPlaceFacts(ctx, id)
	if err != nil {
		return err
	}
	if facts == nil {
		facts = &PlaceFactsReadModel{ID: id, Key: key}
	}
	facts.Version, facts.UpdatedAt = version, at
	return p.readStore.SavePlaceFacts(ctx, facts)
}

func (p *Projector) projectRepositoryDeleted(ctx context.Context, e domain.RepositoryDeleted) error {
	return p.readStore.DeleteRepository(ctx, e.RepositoryID)
}

func (p *Projector) projectNameAdded(ctx context.Context, e domain.NameAdded, version int64, branchID domain.BranchID) error {
	name := &PersonNameReadModel{
		ID:             e.NameID,
		PersonID:       e.PersonID,
		GivenName:      e.GivenName,
		Surname:        e.Surname,
		NamePrefix:     e.NamePrefix,
		NameSuffix:     e.NameSuffix,
		SurnamePrefix:  e.SurnamePrefix,
		Nickname:       e.Nickname,
		NameType:       e.NameType,
		NameTypePhrase: e.NameTypePhrase,
		IsPrimary:      e.IsPrimary,
		Notes:          e.Notes,
		GedcomValue:    e.GedcomValue,
		UpdatedAt:      e.OccurredAt(),
	}

	if err := p.readStore.SavePersonName(ctx, branchID, name); err != nil {
		return err
	}

	return p.updatePersonForName(ctx, branchID, name, version)
}

func (p *Projector) projectNameUpdated(ctx context.Context, e domain.NameUpdated, version int64, branchID domain.BranchID) error {
	name := &PersonNameReadModel{
		ID:             e.NameID,
		PersonID:       e.PersonID,
		GivenName:      e.GivenName,
		Surname:        e.Surname,
		NamePrefix:     e.NamePrefix,
		NameSuffix:     e.NameSuffix,
		SurnamePrefix:  e.SurnamePrefix,
		Nickname:       e.Nickname,
		NameType:       e.NameType,
		NameTypePhrase: e.NameTypePhrase,
		IsPrimary:      e.IsPrimary,
		Notes:          e.Notes,
		GedcomValue:    e.GedcomValue,
		UpdatedAt:      e.OccurredAt(),
	}
	stored, err := p.readStore.GetPersonName(ctx, branchID, e.NameID)
	if err != nil {
		return fmt.Errorf("get name for update: %w", err)
	}
	if name.GedcomValue == "" && stored != nil && sameNameParts(stored, name) {
		name.GedcomValue = stored.GedcomValue
	}

	if err := p.readStore.SavePersonName(ctx, branchID, name); err != nil {
		return err
	}

	return p.updatePersonForName(ctx, branchID, name, version)
}

// sameNameParts reports whether a and b hold the same name parts. A name keeps
// the GEDCOM NAME value it was imported with only while they are unchanged:
// after an edit to a part, the value no longer spells the name (#1850).
func sameNameParts(a, b *PersonNameReadModel) bool {
	return a.GivenName == b.GivenName && a.Surname == b.Surname &&
		a.NamePrefix == b.NamePrefix && a.NameSuffix == b.NameSuffix &&
		a.SurnamePrefix == b.SurnamePrefix && a.Nickname == b.Nickname
}

func (p *Projector) projectNameRemoved(ctx context.Context, e domain.NameRemoved, version int64, branchID domain.BranchID) error {
	if err := p.readStore.DeletePersonName(ctx, branchID, e.NameID); err != nil {
		return err
	}

	// Update person version to stay in sync with event stream
	return p.updatePersonVersion(ctx, branchID, e.PersonID, version)
}

// Primary name sync (#1093, docs/CONVENTIONS.md "Person Name and Primary Name"):
// a person's given_name/surname always mirror its primary name. PersonUpdated
// (and PersonMerged's resolved fields) copy onto the primary name; a primary
// NameAdded/NameUpdated copies onto the person. Both directions live here in the
// projection, so a replay of the log rebuilds the same agreement.

// updatePersonForName brings a person in line with one of its names after a
// NameAdded/NameUpdated: the version always follows the event stream, and a
// primary name also sets the person's given name and surname.
func (p *Projector) updatePersonForName(ctx context.Context, branchID domain.BranchID, name *PersonNameReadModel, version int64) error {
	person, err := p.readStore.GetPerson(ctx, branchID, name.PersonID)
	if err != nil {
		return fmt.Errorf("get person for name update: %w", err)
	}
	if person == nil {
		// Person may not exist yet if events are out of order
		return nil
	}
	renamed := name.IsPrimary && (person.GivenName != name.GivenName || person.Surname != name.Surname)
	if renamed {
		person.GivenName = name.GivenName
		person.Surname = name.Surname
		person.FullName = domain.JoinFullName(name.GivenName, name.Surname)
		person.UpdatedAt = name.UpdatedAt
	}
	person.Version = version
	return p.readStore.SavePerson(ctx, branchID, person)
}

// syncPrimaryNameFromPerson copies a person's given name and surname onto its
// primary name, if it has one and they differ.
func (p *Projector) syncPrimaryNameFromPerson(ctx context.Context, branchID domain.BranchID, person *PersonReadModel, at time.Time) error {
	names, err := p.readStore.GetPersonNames(ctx, branchID, person.ID)
	if err != nil {
		return fmt.Errorf("get names for primary name sync: %w", err)
	}
	for i := range names {
		name := &names[i]
		if !name.IsPrimary {
			continue
		}
		if name.GivenName == person.GivenName && name.Surname == person.Surname {
			return nil
		}
		name.GivenName = person.GivenName
		name.Surname = person.Surname
		name.GedcomValue = "" // no longer spells the name (#1850)
		name.UpdatedAt = at
		return p.readStore.SavePersonName(ctx, branchID, name)
	}
	return nil
}

// updatePersonVersion updates a person's version in the read model.
func (p *Projector) updatePersonVersion(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, version int64) error {
	person, err := p.readStore.GetPerson(ctx, branchID, personID)
	if err != nil {
		return fmt.Errorf("get person for version update: %w", err)
	}
	if person == nil {
		// Person may not exist yet if events are out of order
		return nil
	}
	person.Version = version
	return p.readStore.SavePerson(ctx, branchID, person)
}

// projectPersonMerged handles the PersonMerged event by updating the survivor,
// transferring relationships/data, and deleting the merged person.
func (p *Projector) projectPersonMerged(ctx context.Context, e domain.PersonMerged, version int64, branchID domain.BranchID) error {
	// 1. Update survivor person with resolved fields
	survivor, err := p.readStore.GetPerson(ctx, branchID, e.SurvivorID)
	if err != nil {
		return err
	}
	if survivor == nil {
		return nil // Survivor doesn't exist, skip
	}

	// Apply resolved fields to survivor (same logic as PersonUpdated)
	for key, value := range e.ResolvedFields {
		switch key {
		case "given_name":
			if v, ok := value.(string); ok {
				survivor.GivenName = v
				survivor.FullName = domain.JoinFullName(v, survivor.Surname)
			}
		case "surname":
			if v, ok := value.(string); ok {
				survivor.Surname = v
				survivor.FullName = domain.JoinFullName(survivor.GivenName, v)
			}
		case "gender":
			if v, ok := value.(string); ok {
				survivor.Gender = domain.Gender(v)
			}
		case "birth_date":
			if v, ok := value.(string); ok {
				survivor.BirthDateRaw = v
				gd := domain.ParseGenDate(v)
				survivor.BirthDateSort = SortTime(&gd)
			}
		case "birth_place":
			if v, ok := value.(string); ok {
				survivor.BirthPlace = v
			}
		case "death_date":
			if v, ok := value.(string); ok {
				survivor.DeathDateRaw = v
				gd := domain.ParseGenDate(v)
				survivor.DeathDateSort = SortTime(&gd)
			}
		case "death_place":
			if v, ok := value.(string); ok {
				survivor.DeathPlace = v
			}
		// A place's coordinate pair follows the place (#1799); nil clears it.
		case "birth_place_lat":
			if v, ok := changeCoordinate(value); ok {
				survivor.BirthPlaceLat = v
			}
		case "birth_place_long":
			if v, ok := changeCoordinate(value); ok {
				survivor.BirthPlaceLong = v
			}
		case "birth_place_origin":
			if v, ok := domain.CoordinateOriginFromChange(value); ok {
				survivor.BirthPlaceOrigin = v
			}
		case "death_place_lat":
			if v, ok := changeCoordinate(value); ok {
				survivor.DeathPlaceLat = v
			}
		case "death_place_long":
			if v, ok := changeCoordinate(value); ok {
				survivor.DeathPlaceLong = v
			}
		case "death_place_origin":
			if v, ok := domain.CoordinateOriginFromChange(value); ok {
				survivor.DeathPlaceOrigin = v
			}
		case "birth_type_detail":
			if v, ok := value.(string); ok {
				survivor.BirthTypeDetail = v
			}
		case "death_type_detail":
			if v, ok := value.(string); ok {
				survivor.DeathTypeDetail = v
			}
		case "notes":
			if v, ok := value.(string); ok {
				survivor.Notes = v
			}
		case "research_status":
			if v, ok := value.(string); ok {
				survivor.ResearchStatus = domain.ParseResearchStatus(v)
			}
		case "restriction":
			if v, ok := value.(string); ok {
				survivor.Restriction = domain.Restriction(v)
			}
		case "living_override":
			if v, ok := value.(string); ok {
				survivor.LivingOverride = domain.LivingOverride(v)
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "PersonMerged", "key", key)
		}
	}

	// Birth and death notes are not resolved fields: the merged person's are
	// added to the survivor's, so neither is lost, even when the birth or death
	// date or place resolved to the merged person (#1250). They come from the
	// event's snapshot, so a replay derives the same result.
	survivor.BirthNotes = joinMergedNotes(survivor.BirthNotes, e.MergedPersonSnapshot["birth_notes"])
	survivor.DeathNotes = joinMergedNotes(survivor.DeathNotes, e.MergedPersonSnapshot["death_notes"])

	// The event holds the marks as the merge saw them. The merged person's row
	// can be more protected by now: a branch merge replays the event onto a main
	// that marked them after the fork. What moves to the survivor takes that
	// protection with it (ADR-008). A re-run after the row is deleted finds the
	// marks on the survivor, where protectMergeSurvivor saved them.
	merged, err := p.readStore.GetPerson(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch merged person %s: %w", e.MergedID, err)
	}
	if merged != nil {
		if merged.Restriction.IsPrivate() && !survivor.Restriction.IsPrivate() {
			survivor.Restriction = survivor.Restriction.WithPrivate(true)
		}
		if merged.LivingOverride.Protection() > survivor.LivingOverride.Protection() {
			survivor.LivingOverride = merged.LivingOverride
		}
	}

	survivor.Version = version
	survivor.UpdatedAt = e.OccurredAt()
	// The survivor row — and with it the version — is saved LAST (step 14), not
	// here. A branch merge replays PersonMerged onto main, and a resumed merge
	// (#685) repairs a half-projected replay by re-running every event past the
	// row's version. Saving the version first would leave a merge that failed
	// midway looking finished; saving it last makes a partial projection read
	// as behind, so the repair re-runs the whole merge. Every step below is an
	// upsert, a re-link or a delete, so re-running it is safe.
	//
	// Only the private mark and living override are saved now, ahead of
	// everything the merge moves.
	if err := p.protectMergeSurvivor(ctx, branchID, survivor); err != nil {
		return err
	}

	// 2. Update families where merged person is a partner, and the pedigree
	// edges of their children, which name the partner as father or mother.
	families, err := p.readStore.GetFamiliesForPerson(ctx, branchID, e.MergedID)
	if err != nil {
		return err
	}
	for _, family := range families {
		if family.Partner1ID != nil && *family.Partner1ID == e.MergedID {
			family.Partner1ID = &e.SurvivorID
		}
		if family.Partner2ID != nil && *family.Partner2ID == e.MergedID {
			family.Partner2ID = &e.SurvivorID
		}
		family.UpdatedAt = e.OccurredAt()
		if err := p.readStore.SaveFamily(ctx, branchID, &family); err != nil {
			return err
		}
		if err := p.relinkChildEdges(ctx, branchID, &family, e.MergedID, survivor); err != nil {
			return err
		}
	}

	// 3. Update pedigree edges where merged person is a parent
	// (We need to find all children who have the merged person as father/mother)
	// This requires iterating through all pedigree edges - a bit expensive but necessary
	// For now, handle the merged person's own pedigree edge (if they are a child somewhere)
	mergedEdge, err := p.readStore.GetPedigreeEdge(ctx, branchID, e.MergedID)
	if err != nil {
		return err
	}
	if mergedEdge != nil {
		// Transfer the merged person's child links, every one of them, as a
		// person can be a child of several families (#1848).
		mergedChildFamilies, err := p.readStore.GetChildFamilies(ctx, branchID, e.MergedID)
		if err != nil {
			return err
		}
		// Check if survivor already has a child-family relationship
		survivorChildFamilies, err := p.readStore.GetChildFamilies(ctx, branchID, e.SurvivorID)
		if err != nil {
			return err
		}
		// Read every link before the first write, so a failed read leaves the
		// transfer whole for a re-run.
		mergedLinks := make([]*FamilyChildReadModel, len(mergedChildFamilies))
		for i := range mergedChildFamilies {
			mergedLinks[i], err = p.childLink(ctx, branchID, mergedChildFamilies[i].ID, e.MergedID)
			if err != nil {
				return err
			}
		}
		// The survivor's own link to each of those families they are a child of
		// too takes what only the merged person's holds (#2283). It is saved
		// before anything of the merged person's is deleted, so a re-run after
		// a failure still finds their link.
		for _, mergedLink := range mergedLinks {
			if !slices.ContainsFunc(survivorChildFamilies, func(f FamilyReadModel) bool { return f.ID == mergedLink.FamilyID }) {
				continue
			}
			own, err := p.childLink(ctx, branchID, mergedLink.FamilyID, e.SurvivorID)
			if err != nil {
				return err
			}
			kept, _ := MergeChildLinks(*own, *mergedLink)
			if reflect.DeepEqual(kept, *own) {
				continue
			}
			if err := p.readStore.SaveFamilyChild(ctx, branchID, &kept); err != nil {
				return fmt.Errorf("merge child link of %s into survivor %s: %w", e.MergedID, e.SurvivorID, err)
			}
		}
		if len(mergedChildFamilies) > 0 {
			// Delete old pedigree edge
			if err := p.readStore.DeletePedigreeEdge(ctx, branchID, e.MergedID); err != nil {
				return err
			}
		}
		for i := range mergedChildFamilies {
			mergedChildFamily := &mergedChildFamilies[i]
			// Delete old family-child record
			if err := p.readStore.DeleteFamilyChild(ctx, branchID, mergedChildFamily.ID, e.MergedID); err != nil {
				return err
			}
			if len(survivorChildFamilies) == 0 {
				// Survivor doesn't have a child-family, transfer the relationship
				// with everything the link holds (#1935). The names are the
				// merged person's, and are resolved on read.
				link := mergedLinks[i]
				link.PersonID = e.SurvivorID
				link.PersonGivenName, link.PersonSurname = "", ""
				if err := p.readStore.SaveFamilyChild(ctx, branchID, link); err != nil {
					return err
				}

				// Update family child count
				mergedChildFamily.ChildCount-- // We removed merged
				mergedChildFamily.ChildCount++ // We added survivor (net 0 change if same family)
				mergedChildFamily.UpdatedAt = e.OccurredAt()
				if err := p.readStore.SaveFamily(ctx, branchID, mergedChildFamily); err != nil {
					return err
				}
				continue
			}
			// The survivor already is a child. The command refuses a merge
			// unless every family the merged person is a child of is one the
			// survivor is a child of too (ErrChildFamilyConflict), and a branch
			// merge refuses to replay one onto a main where they have become
			// children of different families (collectPersonMergeBlockers), so
			// this is one of the survivor's families, whose link has taken the
			// merged person's details above, or a log written before those
			// guards. Either way the merged person's link is gone:
			// recount the family's children rather than leave its child count
			// counting them.
			if !slices.ContainsFunc(survivorChildFamilies, func(f FamilyReadModel) bool { return f.ID == mergedChildFamily.ID }) {
				slog.Warn("projection: person merge dropped the merged person's child link; the survivor is a child of another family",
					"merged_id", e.MergedID, "survivor_id", e.SurvivorID,
					"dropped_family_id", mergedChildFamily.ID, "survivor_family_id", survivorChildFamilies[0].ID)
			}
			if err := p.recountFamilyChildren(ctx, branchID, mergedChildFamily, e.OccurredAt()); err != nil {
				return err
			}
		}
		if len(mergedChildFamilies) > 0 && len(survivorChildFamilies) == 0 {
			// Create pedigree edge for survivor
			edge := &PedigreeEdge{
				PersonID: e.SurvivorID,
				FatherID: mergedEdge.FatherID,
				MotherID: mergedEdge.MotherID,
			}
			if err := p.readStore.SavePedigreeEdge(ctx, branchID, edge); err != nil {
				return err
			}
		}
	}

	// 4. Reassign citations from merged person to survivor
	citations, err := p.readStore.GetCitationsForPerson(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch citations for merged person %s: %w", e.MergedID, err)
	}
	for _, citation := range citations {
		citation.FactOwnerID = e.SurvivorID
		citation.FactID = mergedOwnFact(citation.FactID, e)
		if err := p.readStore.SaveCitation(ctx, branchID, &citation); err != nil {
			return fmt.Errorf("migrate citation %s for merged person %s: %w", citation.ID, e.MergedID, err)
		}
	}

	// 5. Transfer PersonName records from merged to survivor
	names, err := p.readStore.GetPersonNames(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch person names for merged person %s: %w", e.MergedID, err)
	}
	for _, name := range names {
		// Change the person ID to survivor and mark as non-primary
		name.PersonID = e.SurvivorID
		name.IsPrimary = false // Transferred names become alternate names
		name.UpdatedAt = e.OccurredAt()
		if err := p.readStore.SavePersonName(ctx, branchID, &name); err != nil {
			return fmt.Errorf("migrate person name %s for merged person %s: %w", name.ID, e.MergedID, err)
		}
	}
	// The resolved given name and surname also apply to the survivor's primary name.
	if err := p.syncPrimaryNameFromPerson(ctx, branchID, survivor, e.OccurredAt()); err != nil {
		return fmt.Errorf("sync primary name for survivor %s: %w", e.SurvivorID, err)
	}

	// 6. Transfer life events from merged person to survivor. The mark on
	// the birth or death event holding the record BIRT's or DEAT's detail
	// follows the birth or death date and place, as the TYPE does, so the
	// survivor keeps at most one of each (#1721): the merged person's when
	// either resolves to it, else its own. A re-run (see above) finds the
	// events an earlier attempt transferred among the survivor's: being the
	// merged person's, they keep their mark.
	resolved := func(field string) bool { _, ok := e.ResolvedFields[field]; return ok }
	fromMerged := map[domain.FactType]bool{
		domain.FactPersonBirth: resolved("birth_date") || resolved("birth_place"),
		domain.FactPersonDeath: resolved("death_date") || resolved("death_place"),
	}
	if fromMerged[domain.FactPersonBirth] || fromMerged[domain.FactPersonDeath] {
		own, err := p.readStore.ListEventsForPerson(ctx, branchID, e.SurvivorID)
		if err != nil {
			return fmt.Errorf("fetch events for survivor %s: %w", e.SurvivorID, err)
		}
		for _, event := range own {
			if !event.HoldsRecordDetail || !fromMerged[event.FactType] || slices.Contains(e.TransferredEventIDs, event.ID) {
				continue
			}
			event.HoldsRecordDetail = false
			if err := p.readStore.SaveEvent(ctx, branchID, &event); err != nil {
				return fmt.Errorf("unmark event %s for survivor %s: %w", event.ID, e.SurvivorID, err)
			}
		}
	}
	events, err := p.readStore.ListEventsForPerson(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch events for merged person %s: %w", e.MergedID, err)
	}
	for _, event := range events {
		event.OwnerID = e.SurvivorID
		event.HoldsRecordDetail = event.HoldsRecordDetail && fromMerged[event.FactType]
		if err := p.readStore.SaveEvent(ctx, branchID, &event); err != nil {
			return fmt.Errorf("migrate event %s for merged person %s: %w", event.ID, e.MergedID, err)
		}
	}

	// 7. Transfer media from merged person to survivor. The survivor keeps
	// their own profile photo; the merged person's shown one becomes theirs
	// only when they have none, and every other mark is cleared, so the
	// survivor has at most one (#1871). Read both before any media moves.
	mediaList, _, err := p.readStore.ListMediaForEntity(ctx, "person", e.MergedID, ListOptions{Limit: 10000, BranchID: branchID})
	if err != nil {
		return fmt.Errorf("fetch media for merged person %s: %w", e.MergedID, err)
	}
	photos, err := p.readStore.ListProfilePhotos(ctx, branchID, []uuid.UUID{e.SurvivorID, e.MergedID})
	if err != nil {
		return fmt.Errorf("fetch profile photos of persons %s and %s: %w", e.SurvivorID, e.MergedID, err)
	}
	var keptPhoto uuid.UUID // the merged person's photo the survivor takes, if any
	for _, photo := range photos {
		if photo.EntityID == e.SurvivorID {
			keptPhoto = uuid.Nil
			break
		}
		keptPhoto = photo.ID
	}
	for _, media := range mediaList {
		media.EntityID = e.SurvivorID
		media.ProfilePhoto = media.ProfilePhoto && media.ID == keptPhoto
		media.FactID = mergedOwnFact(media.FactID, e)
		var more []domain.MediaPlace // a new slice: the store may share the old one
		for _, place := range media.MorePlaces {
			place.FactID = mergedOwnFact(place.FactID, e)
			more = append(more, place)
		}
		media.MorePlaces = more
		media.UpdatedAt = e.OccurredAt()
		if err := p.readStore.SaveMedia(ctx, branchID, &media); err != nil {
			return fmt.Errorf("migrate media %s for merged person %s: %w", media.ID, e.MergedID, err)
		}
	}

	// 8. Transfer attributes from merged person to survivor
	attributes, err := p.readStore.ListAttributesForPerson(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch attributes for merged person %s: %w", e.MergedID, err)
	}
	for _, attr := range attributes {
		attr.PersonID = e.SurvivorID
		if err := p.readStore.SaveAttribute(ctx, branchID, &attr); err != nil {
			return fmt.Errorf("migrate attribute %s for merged person %s: %w", attr.ID, e.MergedID, err)
		}
	}

	// 9. Transfer evidence analyses from merged person to survivor
	analyses, err := p.readStore.GetAnalysesBySubject(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch evidence analyses for merged person %s: %w", e.MergedID, err)
	}
	for _, analysis := range analyses {
		analysis.SubjectID = e.SurvivorID
		analysis.FactID = mergedOwnFact(analysis.FactID, e)
		if err := p.readStore.SaveEvidenceAnalysis(ctx, branchID, &analysis); err != nil {
			return fmt.Errorf("migrate evidence analysis %s for merged person %s: %w", analysis.ID, e.MergedID, err)
		}
	}

	// 10. Transfer evidence conflicts from merged person to survivor
	conflicts, err := p.readStore.GetConflictsForSubject(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch evidence conflicts for merged person %s: %w", e.MergedID, err)
	}
	for _, conflict := range conflicts {
		conflict.SubjectID = e.SurvivorID
		conflict.FactID = mergedOwnFact(conflict.FactID, e)
		if err := p.readStore.SaveEvidenceConflict(ctx, branchID, &conflict); err != nil {
			return fmt.Errorf("migrate evidence conflict %s for merged person %s: %w", conflict.ID, e.MergedID, err)
		}
	}

	// 11. Transfer research logs from merged person to survivor
	researchLogs, err := p.readStore.GetResearchLogsForSubject(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch research logs for merged person %s: %w", e.MergedID, err)
	}
	for _, log := range researchLogs {
		log.SubjectID = e.SurvivorID
		if err := p.readStore.SaveResearchLog(ctx, branchID, &log); err != nil {
			return fmt.Errorf("migrate research log %s for merged person %s: %w", log.ID, e.MergedID, err)
		}
	}

	// 12. Transfer proof summaries from merged person to survivor
	summaries, err := p.readStore.GetProofSummariesBySubject(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch proof summaries for merged person %s: %w", e.MergedID, err)
	}
	for _, summary := range summaries {
		summary.SubjectID = e.SurvivorID
		summary.FactID = mergedOwnFact(summary.FactID, e)
		if err := p.readStore.SaveProofSummary(ctx, branchID, &summary); err != nil {
			return fmt.Errorf("migrate proof summary %s for merged person %s: %w", summary.ID, e.MergedID, err)
		}
	}

	// 12b. Move the merged person's photo tags to the survivor (ADR-015 §2),
	// before step 13 deletes them. Like the media, they are moved as the read
	// model has them, which a replay rebuilds in the same order; a branch
	// merge replay so also moves a tag main added after the fork.
	if err := p.relinkPersonTags(ctx, branchID, e.MergedID, &e.SurvivorID); err != nil {
		return err
	}

	// 12c. Add the merged person's REFNs, UIDs, EXIDs (#1937) and kept GEDCOM
	// extensions (#2282) to the survivor's, before step 13 deletes them.
	if err := p.mergeImportedDetails(ctx, branchID, e.MergedID, survivor); err != nil {
		return err
	}

	// 12d. Move the merged person's associations and LDS ordinances (#2282),
	// before step 13 deletes the associations.
	if err := p.relinkPersonAssociations(ctx, branchID, e, survivor); err != nil {
		return err
	}
	if err := p.relinkPersonOrdinances(ctx, branchID, e.MergedID, survivor); err != nil {
		return err
	}

	// 13. Delete merged person from read model
	if err := p.readStore.DeletePerson(ctx, branchID, e.MergedID); err != nil {
		return fmt.Errorf("delete merged person %s: %w", e.MergedID, err)
	}

	// 14. Save the survivor, version included (see step 1), with the living
	// rule's inputs re-derived from the events it now holds.
	if err := p.setLivingFacts(ctx, branchID, survivor); err != nil {
		return err
	}
	return p.readStore.SavePerson(ctx, branchID, survivor)
}

// protectMergeSurvivor saves the private mark and living override a person merge
// gives the survivor on their row as stored, at its old version, so what the
// merged person's record protected is never on a survivor not yet protected
// (ADR-008).
func (p *Projector) protectMergeSurvivor(ctx context.Context, branchID domain.BranchID, survivor *PersonReadModel) error {
	stored, err := p.readStore.GetPerson(ctx, branchID, survivor.ID)
	if err != nil {
		return fmt.Errorf("fetch survivor %s: %w", survivor.ID, err)
	}
	if stored == nil || (stored.Restriction == survivor.Restriction && stored.LivingOverride == survivor.LivingOverride) {
		return nil
	}
	stored.Restriction, stored.LivingOverride = survivor.Restriction, survivor.LivingOverride
	if err := p.readStore.SavePerson(ctx, branchID, stored); err != nil {
		return fmt.Errorf("protect survivor %s: %w", survivor.ID, err)
	}
	return nil
}

// relinkPersonAssociations moves the merged person's associations to the
// survivor of a person merge, on whichever side they name the merged person
// (#2282). One between the two people would link the survivor to themselves: it
// is left as it is, and goes with the merged person's delete.
func (p *Projector) relinkPersonAssociations(ctx context.Context, branchID domain.BranchID, e domain.PersonMerged, survivor *PersonReadModel) error {
	associations, err := p.readStore.ListAssociationsForPerson(ctx, branchID, e.MergedID)
	if err != nil {
		return fmt.Errorf("fetch associations for merged person %s: %w", e.MergedID, err)
	}
	for _, association := range associations {
		if association.PersonID == e.MergedID {
			association.PersonID, association.PersonName = survivor.ID, survivor.FullName
			association.FactID = mergedOwnFact(association.FactID, e)
		}
		if association.AssociateID == e.MergedID {
			association.AssociateID, association.AssociateName = survivor.ID, survivor.FullName
		}
		if association.PersonID == association.AssociateID {
			continue
		}
		if err := p.readStore.SaveAssociation(ctx, branchID, &association); err != nil {
			return fmt.Errorf("migrate association %s for merged person %s: %w", association.ID, e.MergedID, err)
		}
	}
	return nil
}

// relinkPersonOrdinances moves the merged person's LDS ordinances to the
// survivor of a person merge (#2282). Ordinances are main-only (ADR-005), so a
// merge made on a branch leaves them until the branch merge replays it on main.
func (p *Projector) relinkPersonOrdinances(ctx context.Context, branchID domain.BranchID, mergedID uuid.UUID, survivor *PersonReadModel) error {
	if !branchID.IsMain() {
		return nil
	}
	ordinances, err := p.readStore.ListLDSOrdinancesForPerson(ctx, mergedID)
	if err != nil {
		return fmt.Errorf("fetch LDS ordinances for merged person %s: %w", mergedID, err)
	}
	for _, ordinance := range ordinances {
		ordinance.PersonID, ordinance.PersonName = &survivor.ID, survivor.FullName
		if err := p.readStore.SaveLDSOrdinance(ctx, &ordinance); err != nil {
			return fmt.Errorf("migrate LDS ordinance %s for merged person %s: %w", ordinance.ID, mergedID, err)
		}
	}
	return nil
}

// mergeImportedDetails adds to the survivor of a person merge each REFN, UID,
// EXID and kept GEDCOM extension of the merged person that the survivor does
// not have, after their own.
//
// All but the EXIDs are on the survivor's row, which projectPersonMerged
// saves only after it deletes the merged person. They are therefore also saved
// here, on the row as stored and so at its old version: a re-run of a merge
// that failed between the two finds no merged person to read them from. That
// save carries the merge's private mark and living override and comes before
// the EXIDs, so a read never finds the details on a survivor the merge is
// about to protect.
func (p *Projector) mergeImportedDetails(ctx context.Context, branchID domain.BranchID, mergedID uuid.UUID, survivor *PersonReadModel) error {
	merged, err := p.readStore.GetPerson(ctx, branchID, mergedID)
	if err != nil {
		return fmt.Errorf("fetch merged person %s: %w", mergedID, err)
	}
	if merged == nil {
		return nil
	}

	mergedIDs, err := p.personExternalIDs(ctx, branchID, mergedID)
	if err != nil {
		return err
	}
	survivorIDs, err := p.personExternalIDs(ctx, branchID, survivor.ID)
	if err != nil {
		return err
	}
	exids := appendMissing(survivorIDs, mergedIDs)
	refs, uids := appendMissing(survivor.ReferenceNumbers, merged.ReferenceNumbers), appendMissing(survivor.UIDs, merged.UIDs)
	extensions := appendMissingFunc(survivor.GedcomExtensions, merged.GedcomExtensions, sameExtension)
	newEXIDs := len(exids) > len(survivorIDs)
	if !newEXIDs && len(refs) == len(survivor.ReferenceNumbers) && len(uids) == len(survivor.UIDs) &&
		len(extensions) == len(survivor.GedcomExtensions) {
		return nil
	}
	survivor.ReferenceNumbers, survivor.UIDs, survivor.GedcomExtensions = refs, uids, extensions
	stored, err := p.readStore.GetPerson(ctx, branchID, survivor.ID)
	if err != nil {
		return fmt.Errorf("fetch survivor %s: %w", survivor.ID, err)
	}
	if stored == nil {
		return nil
	}
	stored.ReferenceNumbers, stored.UIDs, stored.GedcomExtensions = refs, uids, extensions
	stored.Restriction, stored.LivingOverride = survivor.Restriction, survivor.LivingOverride
	if err := p.readStore.SavePerson(ctx, branchID, stored); err != nil {
		return fmt.Errorf("save imported details of survivor %s: %w", survivor.ID, err)
	}
	if newEXIDs {
		if err := p.replacePersonExternalIDs(ctx, branchID, survivor.ID, exids); err != nil {
			return fmt.Errorf("save external IDs of survivor %s: %w", survivor.ID, err)
		}
	}
	return nil
}

// personExternalIDs returns a person's EXIDs in order.
func (p *Projector) personExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]domain.ExternalIdentifier, error) {
	rows, err := p.readStore.GetPersonExternalIDs(ctx, branchID, personID)
	if err != nil {
		return nil, fmt.Errorf("fetch external IDs of person %s: %w", personID, err)
	}
	ids := make([]domain.ExternalIdentifier, len(rows))
	for i, row := range rows {
		ids[i] = domain.ExternalIdentifier{Value: row.Value, Type: row.Type}
	}
	return ids, nil
}

// appendMissing returns a new slice of have followed by each value of more it
// does not already hold.
func appendMissing[T comparable](have, more []T) []T {
	return appendMissingFunc(have, more, func(a, b T) bool { return a == b })
}

// appendMissingFunc is appendMissing for values equal compares.
func appendMissingFunc[T any](have, more []T, equal func(a, b T) bool) []T {
	all := slices.Clone(have)
	for _, v := range more {
		if !slices.ContainsFunc(all, func(held T) bool { return equal(held, v) }) {
			all = append(all, v)
		}
	}
	return all
}

// sameExtension reports whether two GEDCOM extensions are the same lines in the
// same place.
func sameExtension(a, b domain.GedcomExtension) bool {
	return a.Under == b.Under && slices.Equal(a.Lines, b.Lines)
}

// recountFamilyChildren saves a family with its child count recomputed from
// its child rows. Unlike saveFamilyAfterChildChange it leaves the family's
// version alone: the event recounting it is on another stream.
func (p *Projector) recountFamilyChildren(ctx context.Context, branchID domain.BranchID, family *FamilyReadModel, at time.Time) error {
	children, err := p.readStore.GetFamilyChildren(ctx, branchID, family.ID)
	if err != nil {
		return fmt.Errorf("fetch children of family %s: %w", family.ID, err)
	}
	family.ChildCount = len(children)
	family.UpdatedAt = at
	if err := p.readStore.SaveFamily(ctx, branchID, family); err != nil {
		return fmt.Errorf("recount children of family %s: %w", family.ID, err)
	}
	return nil
}

// joinMergedNotes appends the merged person's notes, a snapshot value, to the
// survivor's, each side's notes staying separate notes (domain.JoinNotes, #1859).
func joinMergedNotes(survivor string, merged any) string {
	m, _ := merged.(string)
	return domain.JoinNotes(survivor, m)
}

// relinkChildEdges points the pedigree edges of a family's children from the
// merged person to the survivor. A child's edge names its parents directly
// (father/mother id and name, projectChildLinked), so re-linking the family's
// partner alone would leave every child's pedigree pointing at a person the
// merge deletes.
//
// It also fills a parent slot the child's link left EMPTY because the merged
// person was missing when it was projected. A branch merge replays a branch
// that linked a child to a family naming the merged person and then merged
// them away; when main has since deleted the merged person, the replayed
// ChildLinkedToFamily finds no row for them and leaves that parent unset
// (#834). The replayed merge re-links the family to the survivor, so the
// child's edge must name the survivor too, as it does on the branch. The slot
// is filled only when the edge still agrees with this family (every parent it
// names is one of the family's partners), so an edge projected from another
// family the child belongs to is not rewritten.
func (p *Projector) relinkChildEdges(ctx context.Context, branchID domain.BranchID, family *FamilyReadModel, mergedID uuid.UUID, survivor *PersonReadModel) error {
	children, err := p.readStore.GetFamilyChildren(ctx, branchID, family.ID)
	if err != nil {
		return fmt.Errorf("fetch children of family %s: %w", family.ID, err)
	}
	for _, child := range children {
		edge, err := p.readStore.GetPedigreeEdge(ctx, branchID, child.PersonID)
		if err != nil {
			return fmt.Errorf("fetch pedigree edge of %s: %w", child.PersonID, err)
		}
		if edge == nil {
			continue
		}
		if !relinkEdgeParent(edge, family, mergedID, survivor) {
			continue
		}
		if err := p.readStore.SavePedigreeEdge(ctx, branchID, edge); err != nil {
			return fmt.Errorf("re-link pedigree edge of %s: %w", child.PersonID, err)
		}
	}
	return nil
}

// relinkEdgeParent applies relinkChildEdges' rules to one child's edge and
// reports whether it changed. family is the family after the merge re-linked
// its partners.
func relinkEdgeParent(edge *PedigreeEdge, family *FamilyReadModel, mergedID uuid.UUID, survivor *PersonReadModel) bool {
	changed := false
	if edge.FatherID != nil && *edge.FatherID == mergedID {
		edge.FatherID = &survivor.ID
		changed = true
	}
	if edge.MotherID != nil && *edge.MotherID == mergedID {
		edge.MotherID = &survivor.ID
		changed = true
	}
	if changed {
		return true
	}
	if !familyHasPartner(family, survivor.ID) || edgeNamesParent(edge, survivor.ID) {
		return false
	}
	for _, parent := range []*uuid.UUID{edge.FatherID, edge.MotherID} {
		if parent != nil && !familyHasPartner(family, *parent) {
			return false // the edge came from another family
		}
	}
	// The same father/mother choice savePedigreeEdgeFromFamily makes.
	return fillGenderParentSlot(edge, survivor) || fillFreeParentSlot(edge, survivor)
}

// familyHasPartner reports whether a person is one of a family's partners.
func familyHasPartner(family *FamilyReadModel, personID uuid.UUID) bool {
	return (family.Partner1ID != nil && *family.Partner1ID == personID) ||
		(family.Partner2ID != nil && *family.Partner2ID == personID)
}

// edgeNamesParent reports whether a pedigree edge names a person as a parent.
func edgeNamesParent(edge *PedigreeEdge, personID uuid.UUID) bool {
	return (edge.FatherID != nil && *edge.FatherID == personID) ||
		(edge.MotherID != nil && *edge.MotherID == personID)
}

// Note projections

func (p *Projector) projectNoteCreated(ctx context.Context, e domain.NoteCreated, version int64, branchID domain.BranchID) error {
	note := &NoteReadModel{
		ID:           e.NoteID,
		Text:         e.Text,
		MIME:         e.MIME,
		Language:     e.Language,
		Translations: e.Translations,
		GedcomXref:   e.GedcomXref,
		Restriction:  e.Restriction,
		Version:      version,
		UpdatedAt:    e.OccurredAt(),
	}

	return p.readStore.SaveNote(ctx, branchID, note)
}

func (p *Projector) projectNoteUpdated(ctx context.Context, e domain.NoteUpdated, version int64, branchID domain.BranchID) error {
	note, err := p.readStore.GetNote(ctx, branchID, e.NoteID)
	if err != nil {
		return err
	}
	if note == nil {
		return nil // Note doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "text":
			if v, ok := ChangeText(value); ok {
				note.Text = v
			}
		case "restriction":
			if v, ok := ChangeText(value); ok {
				note.Restriction = domain.Restriction(v)
			}
		}
	}

	note.Version = version
	note.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveNote(ctx, branchID, note)
}

func (p *Projector) projectNoteDeleted(ctx context.Context, e domain.NoteDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteNote(ctx, branchID, e.NoteID)
}

// Submitter projections

func (p *Projector) projectSubmitterCreated(ctx context.Context, e domain.SubmitterCreated, version int64) error {
	submitter := &SubmitterReadModel{
		ID:         e.SubmitterID,
		Name:       e.Name,
		Address:    e.Address,
		Phone:      e.Phone,
		Email:      e.Email,
		Language:   e.Language,
		MediaID:    e.MediaID,
		GedcomXref: e.GedcomXref,
		Version:    version,
		UpdatedAt:  e.OccurredAt(),
	}

	return p.readStore.SaveSubmitter(ctx, submitter)
}

func (p *Projector) projectSubmitterUpdated(ctx context.Context, e domain.SubmitterUpdated, version int64) error {
	submitter, err := p.readStore.GetSubmitter(ctx, e.SubmitterID)
	if err != nil {
		return err
	}
	if submitter == nil {
		return nil // Submitter doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "name":
			if v, ok := value.(string); ok {
				submitter.Name = v
			}
		// The structured values arrive in their JSON shape (a map, a []any, a
		// string ID) — the live event is canonicalized to what a replay decodes
		// (issue #848) — so each is decoded rather than type-asserted.
		case "address":
			if err := decodeChangeValue(value, &submitter.Address); err != nil {
				return fmt.Errorf("submitter %s change %q: %w", e.SubmitterID, key, err)
			}
		case "phone":
			if err := decodeChangeValue(value, &submitter.Phone); err != nil {
				return fmt.Errorf("submitter %s change %q: %w", e.SubmitterID, key, err)
			}
		case "email":
			if err := decodeChangeValue(value, &submitter.Email); err != nil {
				return fmt.Errorf("submitter %s change %q: %w", e.SubmitterID, key, err)
			}
		case "language":
			if v, ok := value.(string); ok {
				submitter.Language = v
			}
		case "media_id":
			submitter.MediaID = parseOptionalUUID(value)
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "SubmitterUpdated", "key", key)
		}
	}

	submitter.Version = version
	submitter.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveSubmitter(ctx, submitter)
}

func (p *Projector) projectSubmitterDeleted(ctx context.Context, e domain.SubmitterDeleted) error {
	return p.readStore.DeleteSubmitter(ctx, e.SubmitterID)
}

// Historical event projections (#1893). Main-only, like submitters.

func (p *Projector) projectHistoricalEventCreated(ctx context.Context, e domain.HistoricalEventCreated, version int64) error {
	return p.readStore.SaveHistoricalEvent(ctx, &HistoricalEventReadModel{
		ID:        e.HistoricalEventID,
		Name:      e.Name,
		StartYear: e.StartYear,
		EndYear:   e.EndYear,
		Category:  e.Category,
		Countries: e.Countries,
		Citations: e.Citations,
		Version:   version,
		UpdatedAt: e.OccurredAt(),
	})
}

func (p *Projector) projectHistoricalEventUpdated(ctx context.Context, e domain.HistoricalEventUpdated, version int64) error {
	event, err := p.readStore.GetHistoricalEvent(ctx, e.HistoricalEventID)
	if err != nil {
		return err
	}
	if event == nil {
		return nil // not in the read model, skip
	}
	// The values arrive in their JSON shape (a float64, a []any), as a replay
	// decodes them (#848), so each is decoded rather than type-asserted.
	for key, value := range e.Changes {
		var err error
		switch key {
		case "name":
			err = decodeChangeValue(value, &event.Name)
		case "start_year":
			err = decodeChangeValue(value, &event.StartYear)
		case "end_year":
			err = decodeChangeValue(value, &event.EndYear)
		case "category":
			err = decodeChangeValue(value, &event.Category)
		case "countries":
			err = decodeChangeValue(value, &event.Countries)
		case "citations":
			err = decodeChangeValue(value, &event.Citations)
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "HistoricalEventUpdated", "key", key)
		}
		if err != nil {
			return fmt.Errorf("historical event %s change %q: %w", e.HistoricalEventID, key, err)
		}
	}
	// A cleared list is stored as none, as the SQL stores read it back.
	if len(event.Countries) == 0 {
		event.Countries = nil
	}
	if len(event.Citations) == 0 {
		event.Citations = nil
	}
	event.Version = version
	event.UpdatedAt = e.OccurredAt()
	return p.readStore.SaveHistoricalEvent(ctx, event)
}

// Association projections

func (p *Projector) projectAssociationCreated(ctx context.Context, e domain.AssociationCreated, version int64, branchID domain.BranchID) error {
	// Look up person names for denormalization on the event's branch scope so a
	// branch-local person resolves correctly (falls back to main via the overlay).
	personName := ""
	associateName := ""

	if e.FamilyID == nil {
		if person, err := p.readStore.GetPerson(ctx, branchID, e.PersonID); err == nil && person != nil {
			personName = person.FullName
		}
	}
	if associate, err := p.readStore.GetPerson(ctx, branchID, e.AssociateID); err == nil && associate != nil {
		associateName = associate.FullName
	}

	association := &AssociationReadModel{
		ID:            e.AssociationID,
		PersonID:      e.PersonID,
		PersonName:    personName,
		FamilyID:      e.FamilyID,
		FactType:      e.FactType,
		FactID:        e.FactID,
		AssociateID:   e.AssociateID,
		AssociateName: associateName,
		Role:          e.Role,
		Phrase:        e.Phrase,
		Notes:         e.Notes,
		NoteIDs:       e.NoteIDs,
		GedcomXref:    e.GedcomXref,
		Version:       version,
		UpdatedAt:     e.OccurredAt(),
	}

	return p.readStore.SaveAssociation(ctx, branchID, association)
}

func (p *Projector) projectAssociationUpdated(ctx context.Context, e domain.AssociationUpdated, version int64, branchID domain.BranchID) error {
	association, err := p.readStore.GetAssociation(ctx, branchID, e.AssociationID)
	if err != nil {
		return err
	}
	if association == nil {
		return nil // Association doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "role":
			if v, ok := ChangeText(value); ok {
				association.Role = v
			}
		case "phrase":
			if v, ok := ChangeText(value); ok {
				association.Phrase = v
			}
		case "notes":
			if v, ok := ChangeText(value); ok {
				association.Notes = v
			}
		case "note_ids":
			if ids, ok := decodeUUIDList(value); ok {
				association.NoteIDs = ids
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "AssociationUpdated", "key", key)
		}
	}

	association.Version = version
	association.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveAssociation(ctx, branchID, association)
}

func (p *Projector) projectAssociationDeleted(ctx context.Context, e domain.AssociationDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteAssociation(ctx, branchID, e.AssociationID)
}

// decodeUUIDList reads a list-of-UUIDs change value in either of the shapes it
// reaches a projection in: []uuid.UUID when the command projects its own event,
// or []any of strings when the event was decoded from the event store (a
// rebuild, or a branch merge replaying the branch's events onto main). ok is
// false when the value is neither, or any element is not a UUID, so a malformed
// change is skipped rather than half-applied.
func decodeUUIDList(value any) ([]uuid.UUID, bool) {
	switch v := value.(type) {
	case []uuid.UUID:
		return v, true
	case []any:
		ids := make([]uuid.UUID, 0, len(v))
		for _, item := range v {
			str, ok := item.(string)
			if !ok {
				return nil, false
			}
			id, err := uuid.Parse(str)
			if err != nil {
				return nil, false
			}
			ids = append(ids, id)
		}
		return ids, true
	case nil:
		return nil, true
	default:
		return nil, false
	}
}

// LDS Ordinance projections

func (p *Projector) projectLDSOrdinanceCreated(ctx context.Context, e domain.LDSOrdinanceCreated, version int64, branchID domain.BranchID) error {
	var dateSort *time.Time
	var dateRaw string

	if e.Date != nil {
		dateRaw = e.Date.Raw
		dateSort = SortTime(e.Date)
	}

	// Look up person name for denormalization on the event's branch scope so a
	// branch-local person resolves correctly (falls back to main via the overlay).
	personName := ""
	if e.PersonID != nil {
		if person, err := p.readStore.GetPerson(ctx, branchID, *e.PersonID); err == nil && person != nil {
			personName = person.FullName
		}
	}

	ordinance := &LDSOrdinanceReadModel{
		ID:             e.OrdinanceID,
		Type:           e.Type,
		TypeLabel:      e.Type.Label(),
		PersonID:       e.PersonID,
		PersonName:     personName,
		FamilyID:       e.FamilyID,
		ParentFamilyID: e.ParentFamilyID,
		DateRaw:        dateRaw,
		DateSort:       dateSort,
		Place:          e.Place,
		PlaceLat:       e.PlaceLat,
		PlaceLong:      e.PlaceLong,
		Temple:         e.Temple,
		Status:         e.Status,
		StatusDate:     e.StatusDate,
		StatusTime:     e.StatusTime,
		Notes:          e.Notes,
		Version:        version,
		UpdatedAt:      e.OccurredAt(),
	}

	return p.readStore.SaveLDSOrdinance(ctx, ordinance)
}

func (p *Projector) projectLDSOrdinanceUpdated(ctx context.Context, e domain.LDSOrdinanceUpdated, version int64) error {
	ordinance, err := p.readStore.GetLDSOrdinance(ctx, e.OrdinanceID)
	if err != nil {
		return err
	}
	if ordinance == nil {
		return nil // Ordinance doesn't exist in read model, skip
	}

	// Apply changes
	for key, value := range e.Changes {
		switch key {
		case "date":
			if v, ok := value.(string); ok {
				ordinance.DateRaw = v
				gd := domain.ParseGenDate(v)
				ordinance.DateSort = SortTime(&gd)
			}
		case "place":
			if v, ok := value.(string); ok {
				// The coordinates locate the place they came with, so a new
				// place drops them (#1857).
				if v != ordinance.Place {
					ordinance.PlaceLat, ordinance.PlaceLong = nil, nil
				}
				ordinance.Place = v
			}
		case "temple":
			if v, ok := value.(string); ok {
				ordinance.Temple = v
			}
		case "status":
			if v, ok := value.(string); ok {
				// STAT.DATE dates the status it came with, so a new status
				// drops it and its TIME.
				if v != ordinance.Status {
					ordinance.StatusDate, ordinance.StatusTime = "", ""
				}
				ordinance.Status = v
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "LDSOrdinanceUpdated", "key", key)
		}
	}

	ordinance.Version = version
	ordinance.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveLDSOrdinance(ctx, ordinance)
}

func (p *Projector) projectLDSOrdinanceDeleted(ctx context.Context, e domain.LDSOrdinanceDeleted) error {
	return p.readStore.DeleteLDSOrdinance(ctx, e.OrdinanceID)
}

func (p *Projector) projectEvidenceAnalysisCreated(ctx context.Context, e domain.EvidenceAnalysisCreated, version int64, branchID domain.BranchID) error {
	citationIDsJSON, err := marshalIDList(e.CitationIDs)
	if err != nil {
		return fmt.Errorf("encode citation ids of evidence analysis %s: %w", e.AnalysisID, err)
	}

	analysis := &EvidenceAnalysisReadModel{
		ID:              e.AnalysisID,
		FactType:        e.FactType,
		SubjectID:       e.SubjectID,
		FactID:          e.FactID,
		CitationIDsJSON: citationIDsJSON,
		Conclusion:      e.Conclusion,
		ResearchStatus:  e.ResearchStatus,
		Notes:           e.Notes,
		Version:         version,
		CreatedAt:       e.OccurredAt(),
		UpdatedAt:       e.OccurredAt(),
	}

	return p.readStore.SaveEvidenceAnalysis(ctx, branchID, analysis)
}

func (p *Projector) projectEvidenceAnalysisUpdated(ctx context.Context, e domain.EvidenceAnalysisUpdated, version int64, branchID domain.BranchID) error {
	analysis, err := p.readStore.GetEvidenceAnalysis(ctx, branchID, e.AnalysisID)
	if err != nil {
		return err
	}
	if analysis == nil {
		return nil
	}

	for key, value := range e.Changes {
		switch key {
		case "fact_type":
			if v, ok := value.(string); ok {
				analysis.FactType = domain.FactType(v)
			}
		case "subject_id":
			if v, ok := value.(string); ok {
				if id, err := uuid.Parse(v); err == nil {
					analysis.SubjectID = id
				}
			}
		case "fact_id":
			analysis.FactID = changedFactID(value)
		case "conclusion":
			if v, ok := ChangeText(value); ok {
				analysis.Conclusion = v
			}
		case "notes":
			if v, ok := ChangeText(value); ok {
				analysis.Notes = v
			}
		case "research_status":
			if v, ok := ChangeText(value); ok {
				analysis.ResearchStatus = domain.ResearchStatus(v)
			}
		case "citation_ids":
			text, err := changeJSON(value)
			if err != nil {
				return fmt.Errorf("encode citation ids of evidence analysis %s: %w", e.AnalysisID, err)
			}
			analysis.CitationIDsJSON = text
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "EvidenceAnalysisUpdated", "key", key)
		}
	}

	analysis.Version = version
	analysis.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveEvidenceAnalysis(ctx, branchID, analysis)
}

// changedFactID decodes an Updated event's fact_id change (#1304): a UUID
// string links the artifact to that life event or attribute, and nil (or
// anything unparseable) unlinks it to the fact as a whole.
func changedFactID(value any) *uuid.UUID {
	if v, ok := value.(string); ok {
		if id, err := uuid.Parse(v); err == nil {
			return &id
		}
	}
	return nil
}

func (p *Projector) projectEvidenceAnalysisDeleted(ctx context.Context, e domain.EvidenceAnalysisDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteEvidenceAnalysis(ctx, branchID, e.AnalysisID)
}

func (p *Projector) projectEvidenceConflictDetected(ctx context.Context, e domain.EvidenceConflictDetected, version int64, branchID domain.BranchID) error {
	return p.saveDetectedConflict(ctx, e, "", version, branchID)
}

// saveDetectedConflict saves the row of a conflict that has just come to be, by
// its detection or a restore, which carries the resolution it had.
func (p *Projector) saveDetectedConflict(ctx context.Context, e domain.EvidenceConflictDetected, resolution string, version int64, branchID domain.BranchID) error {
	analysisIDsJSON, err := marshalIDList(e.AnalysisIDs)
	if err != nil {
		return fmt.Errorf("encode analysis ids of evidence conflict %s: %w", e.ConflictID, err)
	}

	conflict := &EvidenceConflictReadModel{
		ID:              e.ConflictID,
		FactType:        e.FactType,
		SubjectID:       e.SubjectID,
		FactID:          e.FactID,
		AnalysisIDsJSON: analysisIDsJSON,
		Description:     e.Description,
		Resolution:      resolution,
		Status:          e.Status,
		Version:         version,
		CreatedAt:       e.OccurredAt(),
		UpdatedAt:       e.OccurredAt(),
	}

	return p.readStore.SaveEvidenceConflict(ctx, branchID, conflict)
}

func (p *Projector) projectEvidenceConflictResolved(ctx context.Context, e domain.EvidenceConflictResolved, version int64, branchID domain.BranchID) error {
	conflict, err := p.readStore.GetEvidenceConflict(ctx, branchID, e.ConflictID)
	if err != nil {
		return err
	}
	if conflict == nil {
		return nil
	}

	conflict.Resolution = e.Resolution
	conflict.Status = e.Status
	conflict.Version = version
	conflict.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveEvidenceConflict(ctx, branchID, conflict)
}

func (p *Projector) projectResearchLogCreated(ctx context.Context, e domain.ResearchLogCreated, version int64, branchID domain.BranchID) error {
	log := &ResearchLogReadModel{
		ID:                e.LogID,
		SubjectID:         e.SubjectID,
		SubjectType:       e.SubjectType,
		Repository:        e.Repository,
		SearchDescription: e.SearchDescription,
		Outcome:           e.Outcome,
		Notes:             e.Notes,
		SearchDate:        e.SearchDate,
		Version:           version,
		CreatedAt:         e.OccurredAt(),
		UpdatedAt:         e.OccurredAt(),
	}

	return p.readStore.SaveResearchLog(ctx, branchID, log)
}

func (p *Projector) projectResearchLogUpdated(ctx context.Context, e domain.ResearchLogUpdated, version int64, branchID domain.BranchID) error {
	log, err := p.readStore.GetResearchLog(ctx, branchID, e.LogID)
	if err != nil {
		return err
	}
	if log == nil {
		return nil
	}

	for key, value := range e.Changes {
		switch key {
		case "repository":
			if v, ok := ChangeText(value); ok {
				log.Repository = v
			}
		case "search_description":
			if v, ok := ChangeText(value); ok {
				log.SearchDescription = v
			}
		case "outcome":
			if v, ok := ChangeText(value); ok {
				log.Outcome = domain.ResearchOutcome(v)
			}
		case "notes":
			if v, ok := ChangeText(value); ok {
				log.Notes = v
			}
		case "subject_id":
			if v, ok := value.(string); ok {
				if id, err := uuid.Parse(v); err == nil {
					log.SubjectID = id
				}
			}
		case "subject_type":
			if v, ok := value.(string); ok {
				log.SubjectType = v
			}
		case "search_date":
			if v, ok := value.(string); ok {
				if t, err := time.Parse(time.RFC3339, v); err == nil {
					log.SearchDate = t
				}
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "ResearchLogUpdated", "key", key)
		}
	}

	log.Version = version
	log.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveResearchLog(ctx, branchID, log)
}

func (p *Projector) projectResearchLogDeleted(ctx context.Context, e domain.ResearchLogDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteResearchLog(ctx, branchID, e.LogID)
}

func (p *Projector) projectProofSummaryCreated(ctx context.Context, e domain.ProofSummaryCreated, version int64, branchID domain.BranchID) error {
	analysisIDsJSON, err := marshalIDList(e.AnalysisIDs)
	if err != nil {
		return fmt.Errorf("encode analysis ids of proof summary %s: %w", e.SummaryID, err)
	}

	summary := &ProofSummaryReadModel{
		ID:              e.SummaryID,
		FactType:        e.FactType,
		SubjectID:       e.SubjectID,
		FactID:          e.FactID,
		Conclusion:      e.Conclusion,
		Argument:        e.Argument,
		AnalysisIDsJSON: analysisIDsJSON,
		ResearchStatus:  e.ResearchStatus,
		Version:         version,
		CreatedAt:       e.OccurredAt(),
		UpdatedAt:       e.OccurredAt(),
	}

	return p.readStore.SaveProofSummary(ctx, branchID, summary)
}

func (p *Projector) projectProofSummaryUpdated(ctx context.Context, e domain.ProofSummaryUpdated, version int64, branchID domain.BranchID) error {
	summary, err := p.readStore.GetProofSummary(ctx, branchID, e.SummaryID)
	if err != nil {
		return err
	}
	if summary == nil {
		return nil
	}

	for key, value := range e.Changes {
		switch key {
		case "fact_type":
			if v, ok := value.(string); ok {
				summary.FactType = domain.FactType(v)
			}
		case "subject_id":
			if v, ok := value.(string); ok {
				if id, err := uuid.Parse(v); err == nil {
					summary.SubjectID = id
				}
			}
		case "fact_id":
			summary.FactID = changedFactID(value)
		case "conclusion":
			if v, ok := ChangeText(value); ok {
				summary.Conclusion = v
			}
		case "argument":
			if v, ok := ChangeText(value); ok {
				summary.Argument = v
			}
		case "research_status":
			if v, ok := ChangeText(value); ok {
				summary.ResearchStatus = domain.ResearchStatus(v)
			}
		case "analysis_ids":
			text, err := changeJSON(value)
			if err != nil {
				return fmt.Errorf("encode analysis ids of proof summary %s: %w", e.SummaryID, err)
			}
			summary.AnalysisIDsJSON = text
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "ProofSummaryUpdated", "key", key)
		}
	}

	summary.Version = version
	summary.UpdatedAt = e.OccurredAt()

	return p.readStore.SaveProofSummary(ctx, branchID, summary)
}

func (p *Projector) projectProofSummaryDeleted(ctx context.Context, e domain.ProofSummaryDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteProofSummary(ctx, branchID, e.SummaryID)
}

// projectDuplicateDismissed records the pair as not a duplicate on branchID
// (#1036). Re-dismissing a restored pair writes a fresh row, so CreatedAt is
// always the latest dismissal.
func (p *Projector) projectDuplicateDismissed(ctx context.Context, e domain.DuplicateDismissed, version int64, branchID domain.BranchID) error {
	return p.readStore.SaveDuplicateDismissal(ctx, branchID, &DuplicateDismissalReadModel{
		ID:        e.PairID,
		Person1ID: e.Person1ID,
		Person2ID: e.Person2ID,
		Reason:    e.Reason,
		Version:   version,
		CreatedAt: e.OccurredAt(),
		UpdatedAt: e.OccurredAt(),
	})
}

// marshalIDList encodes a GPS artifact's id list as the JSON array its read
// model stores; an empty list is stored as "" (SQL NULL), as before #760.
func marshalIDList(ids []uuid.UUID) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SortTime returns the value a read model's *_date_sort column stores for gd,
// or nil when gd has no sort date: no year, or a historical-calendar date that
// does not convert to Gregorian. It does not test SortDate's result with
// IsZero, because time.Time{} is 1 JAN 1 AD, a real date (#1078).
func SortTime(gd *domain.GenDate) *time.Time {
	if gd == nil || gd.Year == nil {
		return nil
	}
	if _, err := gd.ToGregorian(); err != nil {
		return nil
	}
	t := gd.SortDate()
	return &t
}

// projectBrickWall writes a person's brick-wall status from BrickWallSet
// (resolvedAt nil), BrickWallResolved or BrickWallBackfilled (#802). Each event states the whole
// status, so the row's three brick-wall fields are set outright. Only the
// person's row on branchID is written: a branch row copied from main earlier
// keeps the status it was copied with. The row's UpdatedAt is kept, as the
// person's own fields are unchanged; its version follows the stream.
func (p *Projector) projectBrickWall(ctx context.Context, personID uuid.UUID, note string, since time.Time, resolvedAt *time.Time, version int64, branchID domain.BranchID) error {
	person, err := p.readStore.GetPerson(ctx, branchID, personID)
	if err != nil || person == nil {
		return err
	}
	since = since.UTC()
	person.BrickWallNote, person.BrickWallSince, person.BrickWallResolvedAt = note, &since, nil
	if resolvedAt != nil {
		at := resolvedAt.UTC()
		person.BrickWallResolvedAt = &at
	}
	person.Version = version
	return p.readStore.SavePerson(ctx, branchID, person)
}

// projectImportedValuesBackfilled writes the coordinates and EXIDs a pre-#1225
// import left only in the read model back onto their entity (#1251). It only
// moves the row's version on, as the event is the next one in its stream; the
// row's UpdatedAt is kept, since nobody edited the entity.
func (p *Projector) projectImportedValuesBackfilled(ctx context.Context, e domain.ImportedValuesBackfilled, version int64, branchID domain.BranchID) error {
	switch e.EntityType {
	case domain.BackfillPerson:
		person, err := p.readStore.GetPerson(ctx, branchID, e.EntityID)
		if err != nil {
			return err
		}
		// Main may have deleted the person since; its branch copies still
		// need the coordinates (#1255).
		if person != nil {
			person.BirthPlaceLat, person.BirthPlaceLong = e.BirthPlaceLat, e.BirthPlaceLong
			person.DeathPlaceLat, person.DeathPlaceLong = e.DeathPlaceLat, e.DeathPlaceLong
			person.Version = version
			if err := p.readStore.SavePerson(ctx, branchID, person); err != nil {
				return err
			}
		}
		hasCoordinates := countSet(e.BirthPlaceLat, e.BirthPlaceLong, e.DeathPlaceLat, e.DeathPlaceLong) > 0
		if err := p.backfillBranchCopies(ctx, branchID, hasCoordinates, func(ctx context.Context, b domain.BranchID) error {
			row, err := p.readStore.GetPerson(ctx, b, e.EntityID)
			if err != nil || row == nil {
				return err
			}
			if !fillUnsetCoordinates(e.BranchSetCoordinates[b.String()], []coordinateFill{
				{"birth_place_lat", &row.BirthPlaceLat, e.BirthPlaceLat},
				{"birth_place_long", &row.BirthPlaceLong, e.BirthPlaceLong},
				{"death_place_lat", &row.DeathPlaceLat, e.DeathPlaceLat},
				{"death_place_long", &row.DeathPlaceLong, e.DeathPlaceLong},
			}) {
				return nil
			}
			return p.readStore.SavePerson(ctx, b, row)
		}); err != nil || person == nil || len(e.ExternalIDs) == 0 {
			return err
		}
		// A person merge earlier in the log may have added EXIDs that the
		// backfill, logged from a read model built before #1937, lacks.
		current, err := p.personExternalIDs(ctx, branchID, e.EntityID)
		if err != nil {
			return err
		}
		return p.replacePersonExternalIDs(ctx, branchID, e.EntityID, appendMissing(e.ExternalIDs, current))
	case domain.BackfillLifeEvent:
		event, err := p.readStore.GetEvent(ctx, branchID, e.EntityID)
		if err != nil {
			return err
		}
		if event != nil {
			event.PlaceLat, event.PlaceLong = e.PlaceLat, e.PlaceLong
			event.Version = version
			if err := p.readStore.SaveEvent(ctx, branchID, event); err != nil {
				return err
			}
		}
		return p.backfillBranchCopies(ctx, branchID, countSet(e.PlaceLat, e.PlaceLong) > 0, func(ctx context.Context, b domain.BranchID) error {
			row, err := p.readStore.GetEvent(ctx, b, e.EntityID)
			if err != nil || row == nil {
				return err
			}
			if !fillUnsetCoordinates(e.BranchSetCoordinates[b.String()], []coordinateFill{
				{"place_lat", &row.PlaceLat, e.PlaceLat},
				{"place_long", &row.PlaceLong, e.PlaceLong},
			}) {
				return nil
			}
			return p.readStore.SaveEvent(ctx, b, row)
		})
	case domain.BackfillFamily:
		family, err := p.readStore.GetFamily(ctx, branchID, e.EntityID)
		if err != nil || family == nil {
			return err
		}
		family.Version = version
		if err := p.readStore.SaveFamily(ctx, branchID, family); err != nil {
			return err
		}
		return p.readStore.ReplaceFamilyExternalIDs(ctx, branchID, e.EntityID, externalIDRows(e.ExternalIDs,
			func(seq int, x domain.ExternalIdentifier) FamilyExternalIDReadModel {
				return FamilyExternalIDReadModel{FamilyID: e.EntityID, Sequence: seq, Value: x.Value, Type: x.Type}
			}))
	case domain.BackfillSource:
		source, err := p.readStore.GetSource(ctx, branchID, e.EntityID)
		if err != nil || source == nil {
			return err
		}
		source.Version = version
		if err := p.readStore.SaveSource(ctx, branchID, source); err != nil {
			return err
		}
		return p.readStore.ReplaceSourceExternalIDs(ctx, branchID, e.EntityID, externalIDRows(e.ExternalIDs,
			func(seq int, x domain.ExternalIdentifier) SourceExternalIDReadModel {
				return SourceExternalIDReadModel{SourceID: e.EntityID, Sequence: seq, Value: x.Value, Type: x.Type}
			}))
	case domain.BackfillRepository:
		repo, err := p.readStore.GetRepository(ctx, e.EntityID)
		if err != nil || repo == nil {
			return err
		}
		repo.Version = version
		if err := p.readStore.SaveRepository(ctx, repo); err != nil {
			return err
		}
		return p.readStore.ReplaceRepositoryExternalIDs(ctx, e.EntityID, externalIDRows(e.ExternalIDs,
			func(seq int, x domain.ExternalIdentifier) RepositoryExternalIDReadModel {
				return RepositoryExternalIDReadModel{RepositoryID: e.EntityID, Sequence: seq, Value: x.Value, Type: x.Type}
			}))
	default:
		return fmt.Errorf("imported values backfill names unknown entity type %q", e.EntityType)
	}
}

// coordinateFill pairs a coordinate change key with the field to fill (dst)
// and the value to fill it from (src).
type coordinateFill struct {
	key string
	dst **string
	src *string
}

// fillUnsetCoordinates fills each unset dst from its src, past the keys a
// branch set or cleared itself by an update (branchSet), whose values are the
// branch's own, not main's (#1797, #1950), and reports whether it filled any.
// A backfill's projection uses it to patch a branch copy from main's values,
// and the rebuild to take main's values from a branch copy of a row main no
// longer has (coordinatesMainDeleted).
func fillUnsetCoordinates(branchSet []string, fills []coordinateFill) bool {
	filled := false
	for _, c := range fills {
		if c.src != nil && *c.dst == nil && !slices.Contains(branchSet, c.key) {
			*c.dst, filled = c.src, true
		}
	}
	return filled
}

// backfillBranchCopies runs patch on every research branch once a backfill has
// set main's row (#1254). A branch's first edit of a person or life event
// copies main's row into a branch row of its own. If that copy was made by a
// replay before the backfill set main's coordinates, it lacks them, though
// the branch never changed them (no event but the backfill does). With main's
// row already set, a branch whose row lacks a coordinate main's has must have
// such a copy, since a branch without one reads main's row; patch fills those
// in and leaves every other branch alone. A copy is patched one
// coordinate at a time, past those its branch set or cleared itself by an
// update (#1604), which the backfill names (#1797). The rule only holds when the backfill set
// coordinates (hasCoordinates): for an EXID-only backfill main's row still has
// none, so a branch reading main's row would look like a copy, and saving it
// would give that branch a row of its own that hides main's later edits.
// EXIDs need no patch: a branch without its own EXIDs reads main's. The rule
// also holds once main has deleted the entity: a branch without a copy then
// reads no row at all, so only its own copies are patched (#1255).
func (p *Projector) backfillBranchCopies(ctx context.Context, branchID domain.BranchID, hasCoordinates bool, patch func(context.Context, domain.BranchID) error) error {
	if !branchID.IsMain() || p.branchStore == nil || !hasCoordinates {
		return nil
	}
	branches, err := p.branchStore.List(ctx)
	if err != nil {
		return fmt.Errorf("list branches for the backfill: %w", err)
	}
	for _, b := range branches {
		if err := patch(ctx, domain.BranchID(b.ID)); err != nil {
			return fmt.Errorf("backfill branch %s: %w", b.ID, err)
		}
	}
	return nil
}

// mergedOwnFact returns the fact_id a citation, media item or GPS artifact
// of the merged person keeps when it moves to the survivor. One that named
// the merged person's own birth or death (fact_id = the merged ID, #1319)
// names the survivor's; any other is unchanged.
func mergedOwnFact(factID *uuid.UUID, e domain.PersonMerged) *uuid.UUID {
	if factID != nil && *factID == e.MergedID {
		survivor := e.SurvivorID
		return &survivor
	}
	return factID
}
