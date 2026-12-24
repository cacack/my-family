package command

import (
	"slices"
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// TestMergeInverses_CoverEveryBranchAwareEventType (#842): a revert must know,
// for every event type a merge can replay, what undoes it or why nothing does.
func TestMergeInverses_CoverEveryBranchAwareEventType(t *testing.T) {
	for eventType := range branchAwareEventTypes {
		inverse, ok := mergeInverses[eventType]
		if !ok {
			t.Errorf("%s has no inverse: add it to mergeInverses, with the event that undoes it or why none does", eventType)
			continue
		}
		if (inverse.undo == "") == (inverse.refusal == "") {
			t.Errorf("%s needs either an undo event or a refusal, not both: %+v", eventType, inverse)
		}
		spec, ok := recordSpecs[inverse.kind]
		if !ok || spec.read == nil || spec.decode == nil || spec.deleted == nil {
			t.Errorf("%s changes a %q, which recordSpecs does not describe", eventType, inverse.kind)
		}
		if !slices.Contains(revertOrder, inverse.kind) {
			t.Errorf("revertOrder has no place for a %q", inverse.kind)
		}
		if inverse.undo != "" {
			stored := repository.StoredEvent{EventType: inverse.undo, Data: []byte("{}")}
			if _, err := stored.DecodeEvent(); err != nil {
				t.Errorf("%s is undone by %s, which does not decode: %v", eventType, inverse.undo, err)
			}
		}
	}
	for eventType := range mergeInverses {
		if _, ok := branchAwareEventTypes[eventType]; !ok {
			t.Errorf("%s has an inverse but no branch can hold it", eventType)
		}
	}
}
