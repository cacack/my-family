package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// RevertFieldValues is one field of a record whose merge is to be reverted
// (ADR-019 §4), valued before the merge, just after it and now. A nil value
// means the field is not set.
type RevertFieldValues struct {
	Field  string
	Label  string
	Before *string
	After  *string
	Now    *string
}

// StatesToDescribe is one record's fields to describe, and its three states,
// as a merge's conflicts hold them: by change key, with names and child links
// under "names[<id>]" and "children[<person id>]".
type StatesToDescribe struct {
	Fields             []string
	Before, After, Now map[string]any
}

// DescribeStates puts the fields of every record into words, with ids resolved
// to names as main has them, in one batched lookup. The result has an entry
// per record.
func (s *BranchService) DescribeStates(ctx context.Context, records []StatesToDescribe) ([][]RevertFieldValues, error) {
	type sides [3]*conflictState
	states := make([]sides, len(records))
	refs := newConflictRefs()
	for i, r := range records {
		for j, fields := range []map[string]any{r.Before, r.After, r.Now} {
			states[i][j] = stateOfFields(fields)
			registerConflictRefs(refs, states[i][j], r.Fields)
		}
	}
	described := make([][]RevertFieldValues, len(records))
	if len(records) == 0 {
		return described, nil
	}

	desc := &historyDescription{states: map[uuid.UUID]*streamState{}, placeholderUnresolved: s.redactor().placeholderUnresolved(ctx)}
	var err error
	if desc.names, err = s.historyService.resolveEntityNamesOn(ctx, domain.MainBranchID, refs.named); err != nil {
		return nil, fmt.Errorf("resolve referenced names: %w", err)
	}
	if err := s.historyService.foldStreams(ctx, domain.MainBranchID, desc, refs.unnamedIDs(desc.names)); err != nil {
		return nil, err
	}

	for i, r := range records {
		for _, field := range r.Fields {
			value := func(side int) *string {
				if field == domain.MediaPlacesChange {
					return describePlaces(states[i][side].st.fields[field])
				}
				return desc.conflictValue(states[i][side], field)
			}
			described[i] = append(described[i], RevertFieldValues{
				Field: field, Label: desc.conflictFieldLabel(field), Before: value(0), After: value(1), Now: value(2),
			})
		}
	}
	return described, nil
}

// stateOfFields is the state fields hold.
func stateOfFields(fields map[string]any) *conflictState {
	state := newConflictState()
	for field, value := range fields {
		if id, ok := bracketID(field, childFieldPrefix); ok {
			if value != nil {
				state.children[id] = relationLinked
			}
			continue
		}
		if id, ok := bracketID(field, nameFieldPrefix); ok {
			if name, ok := value.(map[string]any); ok {
				state.st.names[id.String()] = name
			}
			continue
		}
		state.st.fields[field] = value
	}
	return state
}

// ownerRecordPlace is a media item's place on its owner's record itself.
const ownerRecordPlace = "Its owner's record"

// describePlaces puts a media item's places (domain.MediaPlacesChange) into
// words: the facts and citations it is under. No places is its owner's record.
func describePlaces(value any) *string {
	places, _ := value.([]any)
	labels := make([]string, 0, len(places))
	for _, place := range places {
		fields, _ := place.(map[string]any)
		factType, _ := fields["fact_type"].(string)
		label := ownerRecordPlace
		switch {
		case fields["citation_id"] != nil && factType != "":
			label = "A citation of the " + strings.ToLower(factLabel(factType))
		case fields["citation_id"] != nil:
			label = "A citation"
		case factType != "":
			label = factLabel(factType)
		}
		labels = append(labels, label)
	}
	if len(labels) == 0 {
		return strPtr(ownerRecordPlace)
	}
	return strPtr(strings.Join(labels, "; "))
}
