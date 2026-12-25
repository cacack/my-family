package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// references resolves the records that a rolled-back entity refers to: a
// person merged away since is the person they were merged into, and a record
// that is gone refuses the rollback (RestoreReferenceError). An old version
// names people as they were then, so both a restore and a rollback of an
// entity still there need it.
type references struct {
	rollback *query.RollbackService
	// store is main's read model.
	store repository.ReadModelStore
	// merges maps each person merged away to the person they were merged into.
	merges func(ctx context.Context) (map[uuid.UUID]uuid.UUID, error)
	// streamEnd returns the last event main has on a stream, and whether it
	// has any.
	streamEnd func(ctx context.Context, id uuid.UUID) (streamEnd, bool, error)

	// entityType and entityID are the entity rolled back, which a restore
	// brings back and so counts as there.
	entityType string
	entityID   uuid.UUID
}

// replayReferences resolves references against the end of a replay.
func (h *Handler) replayReferences(main *mainReplay, entityType string, entityID uuid.UUID) references {
	return references{
		rollback: h.rollbackService,
		store:    main.ReadModelStore,
		merges:   func(context.Context) (map[uuid.UUID]uuid.UUID, error) { return main.merges, nil },
		streamEnd: func(_ context.Context, id uuid.UUID) (streamEnd, bool, error) {
			end, ok := main.streams[id]
			return end, ok, nil
		},
		entityType: entityType, entityID: entityID,
	}
}

// liveReferences resolves references against the live read model.
func (h *Handler) liveReferences(entityType string, entityID uuid.UUID) references {
	return references{
		rollback: h.rollbackService,
		store:    h.readStore,
		merges:   h.mergedInto,
		streamEnd: func(ctx context.Context, id uuid.UUID) (streamEnd, bool, error) {
			events, err := h.mainStream(ctx, id)
			if errors.Is(err, query.ErrNoEvents) {
				return streamEnd{}, false, nil
			}
			if err != nil {
				return streamEnd{}, false, err
			}
			last := events[len(events)-1]
			return streamEnd{streamType: last.StreamType, version: last.Version, eventType: last.EventType}, true, nil
		},
		entityType: entityType, entityID: entityID,
	}
}

func (r *references) isRestored(entityType string, id uuid.UUID) bool {
	return r.entityType == entityType && r.entityID == id
}

// person returns the person on main id names now, the one being restored
// included, or nil when they are gone.
func (r *references) person(ctx context.Context, id uuid.UUID) (*uuid.UUID, error) {
	if r.isRestored("Person", id) {
		return &id, nil
	}
	// Most are still there, which needs no search of the log for merges.
	person, err := r.store.GetPerson(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, fmt.Errorf("getting person %s: %w", id, err)
	}
	if person != nil {
		return &id, nil
	}
	merges, err := r.merges(ctx)
	if err != nil {
		return nil, err
	}
	return query.LivePerson(ctx, r.store, merges, &id)
}

// referred returns the person on main that id, a reference of the entity
// rolled back, names now, or refuses the rollback when they are gone.
func (r *references) referred(ctx context.Context, id *uuid.UUID) (*uuid.UUID, error) {
	if id == nil {
		return nil, nil
	}
	person, err := r.person(ctx, *id)
	if err == nil && person == nil {
		err = r.missing(ctx, "person", *id)
	}
	return person, err
}

// missing returns the refusal naming a record main no longer has. kind is its
// entity type.
func (r *references) missing(ctx context.Context, kind string, id uuid.UUID) error {
	described := kind + " " + id.String()
	end, ok, err := r.streamEnd(ctx, id)
	if err != nil {
		return fmt.Errorf("naming missing %s %s: %w", kind, id, err)
	}
	if ok {
		state, err := r.rollback.GetStateAtVersion(ctx, kind, id, end.version)
		if err != nil {
			return fmt.Errorf("naming missing %s %s: %w", kind, id, err)
		}
		text := func(field string) string {
			s, _ := state.State[field].(string)
			return s
		}
		name := domain.JoinFullName(text("given_name"), text("surname"))
		switch kind {
		case "source":
			name = text("title")
		case "repository":
			name = text("name")
		}
		if name != "" {
			described = fmt.Sprintf("%s %q (%s)", kind, name, id)
		}
	}
	return &RestoreReferenceError{Record: strings.ToLower(r.entityType), Missing: described}
}

func (r *references) checkRepository(ctx context.Context, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	repo, err := r.store.GetRepository(ctx, *id)
	if err != nil {
		return err
	}
	if repo == nil {
		return r.missing(ctx, "repository", *id)
	}
	return nil
}

// partnerAsked returns the partner the version asked for has in field, or
// current, the family's partner now, if changes has none. It points the change
// at the person main has now, and drops one that then changes nothing.
func (r *references) partnerAsked(ctx context.Context, changes map[string]any, field string, current *uuid.UUID) (*uuid.UUID, error) {
	value, ok := changes[field]
	if !ok {
		return current, nil
	}
	raw, _ := value.(string)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid %s in rollback changes: %w", ErrInvalidFamilyInput, field, err)
	}
	partner, err := r.referred(ctx, &id)
	if err != nil {
		return nil, err
	}
	setReference(changes, field, *partner, current)
	return partner, nil
}

// setReference points the change of field at id, or drops it when id is what
// the entity has now.
func setReference(changes map[string]any, field string, id uuid.UUID, current *uuid.UUID) {
	if current != nil && *current == id {
		delete(changes, field)
		return
	}
	changes[field] = id.String()
}

// resolveCitationChanges points the source, owner and fact changes sets on
// the citation current at the records main has now, and drops a change that
// then changes nothing.
func (r *references) resolveCitationChanges(ctx context.Context, current domain.CitationCreated, changes map[string]any) error {
	target := current
	changed := map[string]bool{}
	for field, set := range map[string]func(id uuid.UUID){
		"source_id":     func(id uuid.UUID) { target.SourceID = id },
		"fact_owner_id": func(id uuid.UUID) { target.FactOwnerID = id },
		"fact_id":       func(id uuid.UUID) { target.FactID = &id },
	} {
		// No value clears the fact, the only one of them a citation may lack.
		raw, _ := changes[field].(string)
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return fmt.Errorf("%w: invalid %s in rollback changes: %w", ErrInvalidInput, field, err)
		}
		set(id)
		changed[field] = true
	}
	if changed["source_id"] {
		if err := r.checkSource(ctx, target.SourceID); err != nil {
			return err
		}
		setReference(changes, "source_id", target.SourceID, &current.SourceID)
	}
	if changed["fact_owner_id"] {
		if err := r.resolveOwner(ctx, &target); err != nil {
			return err
		}
		setReference(changes, "fact_owner_id", target.FactOwnerID, &current.FactOwnerID)
	}
	if changed["fact_id"] {
		if err := r.resolveFact(ctx, &target); err != nil {
			return err
		}
		setReference(changes, "fact_id", *target.FactID, current.FactID)
	}
	return nil
}

// resolveCited follows a citation's owner and fact through person merges, and
// refuses one whose source, owner or fact main no longer has.
func (r *references) resolveCited(ctx context.Context, c *domain.CitationCreated) error {
	if err := r.checkSource(ctx, c.SourceID); err != nil {
		return err
	}
	if err := r.resolveOwner(ctx, c); err != nil {
		return err
	}
	return r.resolveFact(ctx, c)
}

func (r *references) checkSource(ctx context.Context, id uuid.UUID) error {
	if r.isRestored("Source", id) {
		return nil
	}
	source, err := r.store.GetSource(ctx, domain.MainBranchID, id)
	if err != nil {
		return err
	}
	if source == nil {
		return r.missing(ctx, "source", id)
	}
	return nil
}

func (r *references) resolveOwner(ctx context.Context, c *domain.CitationCreated) error {
	owner := c.FactOwnerID
	// A family first: only a person needs the log searched for merges.
	family, err := r.store.GetFamily(ctx, domain.MainBranchID, owner)
	if err != nil || family != nil {
		return err
	}
	person, err := r.person(ctx, owner)
	if err != nil {
		return err
	}
	if person != nil {
		c.FactOwnerID = *person
		return nil
	}
	end, had, err := r.streamEnd(ctx, owner)
	if err != nil {
		return err
	}
	if !had {
		// A command does not check that a citation's owner exists, so one main
		// never had is left as it was.
		return nil
	}
	kind := "person"
	if strings.EqualFold(end.streamType, "family") {
		kind = "family"
	}
	return r.missing(ctx, kind, owner)
}

func (r *references) resolveFact(ctx context.Context, c *domain.CitationCreated) error {
	if c.FactID == nil {
		return nil
	}
	exists, err := r.factExists(ctx, *c.FactID)
	if err != nil || exists {
		return err
	}
	// A fact held on the owner's own record (#1319) is the owner.
	self := *c.FactID == c.FactOwnerID
	if !self {
		person, err := r.person(ctx, *c.FactID)
		if err != nil {
			return err
		}
		self = person != nil && *person == c.FactOwnerID
	}
	if !self {
		return r.missing(ctx, "fact", *c.FactID)
	}
	fact := c.FactOwnerID
	c.FactID = &fact
	return nil
}

// factExists reports whether main has the life event, attribute, name or
// association a citation cites.
func (r *references) factExists(ctx context.Context, id uuid.UUID) (bool, error) {
	main := domain.MainBranchID
	for _, isGone := range []func() (bool, error){
		func() (bool, error) { return gone(r.store.GetEvent(ctx, main, id)) },
		func() (bool, error) { return gone(r.store.GetAttribute(ctx, main, id)) },
		func() (bool, error) { return gone(r.store.GetPersonName(ctx, main, id)) },
		func() (bool, error) { return gone(r.store.GetAssociation(ctx, main, id)) },
	} {
		if none, err := isGone(); err != nil || !none {
			return !none, err
		}
	}
	return false, nil
}
