package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// RevertBranchMerge implements StrictServerInterface. It undoes a merge
// (#842); see command.Handler.RevertMerge.
func (ss *StrictServer) RevertBranchMerge(ctx context.Context, request RevertBranchMergeRequestObject) (RevertBranchMergeResponseObject, error) {
	if ss.server.branchStore == nil {
		return RevertBranchMerge503JSONResponse{BranchesUnavailableJSONResponse(errBranchesUnavailable)}, nil
	}
	input := command.RevertMergeInput{BranchID: request.Id}
	if request.Body != nil {
		var err error
		if input.Resolutions, input.Rationales, input.States, err = convertRevertResolutions(request.Body.Resolutions); err != nil {
			return RevertBranchMerge400JSONResponse{BadRequestJSONResponse{Code: "invalid_resolution", Message: err.Error()}}, nil
		}
		if request.Body.Reason != nil {
			input.Reason = *request.Body.Reason
		}
	}

	result, err := ss.server.commandHandler.RevertMerge(ctx, input)
	if err != nil {
		var plan *command.RevertPlan
		if result != nil {
			plan = result.Plan
		}
		if refusal, ok := revertRefusal(err, plan); ok {
			return RevertBranchMerge409JSONResponse(refusal), nil
		}
		if badRequest, ok := revertBadRequest(err); ok {
			return RevertBranchMerge400JSONResponse{badRequest}, nil
		}
		if errors.Is(err, repository.ErrBranchNotFound) {
			return RevertBranchMerge404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Branch not found"}}, nil
		}
		return nil, err
	}

	branch := convertDomainBranchToGenerated(result.Branch)
	ss.addMergeState(ctx, &branch, result.Branch)
	return RevertBranchMerge200JSONResponse{
		Branch:       branch,
		RevertedAt:   result.RevertedAt,
		RecordCount:  result.Plan.RecordCount,
		CountsByType: result.Plan.CountsByType,
		Records:      convertRevertRecords(result.Plan.Records),
	}, nil
}

// PrecheckBranchMergeRevert implements StrictServerInterface. It reports what
// a revert would do, writing nothing; see command.Handler.PrecheckRevert.
func (ss *StrictServer) PrecheckBranchMergeRevert(ctx context.Context, request PrecheckBranchMergeRevertRequestObject) (PrecheckBranchMergeRevertResponseObject, error) {
	if ss.server.branchStore == nil {
		return PrecheckBranchMergeRevert503JSONResponse{BranchesUnavailableJSONResponse(errBranchesUnavailable)}, nil
	}
	input := command.PrecheckRevertInput{BranchID: request.Id}
	if request.Body != nil {
		var err error
		if input.Resolutions, input.Rationales, input.States, err = convertRevertResolutions(request.Body.Resolutions); err != nil {
			return PrecheckBranchMergeRevert400JSONResponse{BadRequestJSONResponse{Code: "invalid_resolution", Message: err.Error()}}, nil
		}
	}

	plan, err := ss.server.commandHandler.PrecheckRevert(ctx, input)
	if err != nil {
		if refusal, ok := revertRefusal(err, nil); ok {
			return PrecheckBranchMergeRevert409JSONResponse(refusal), nil
		}
		if badRequest, ok := revertBadRequest(err); ok {
			return PrecheckBranchMergeRevert400JSONResponse{badRequest}, nil
		}
		if errors.Is(err, repository.ErrBranchNotFound) {
			return PrecheckBranchMergeRevert404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Branch not found"}}, nil
		}
		return nil, err
	}
	out := PrecheckBranchMergeRevert200JSONResponse{
		RecordCount:  plan.RecordCount,
		CountsByType: plan.CountsByType,
		Records:      convertRevertRecords(plan.Records),
		Conflicts:    convertRevertConflicts(plan.Conflicts),
		Blockers:     convertRevertBlockers(plan.Blockers),
	}
	if plan.Refusal != nil {
		refusal, ok := revertRefusal(plan.Refusal, plan)
		if !ok {
			return nil, fmt.Errorf("a revert refused for an unknown reason: %w", plan.Refusal)
		}
		out.Refusal = &refusal
	}
	return out, nil
}

// revertRefusals are the errors that refuse a revert, with the code and the
// message each is reported with.
var revertRefusals = []struct {
	err     error
	code    BranchMergeRevertErrorCode
	message string
}{
	{command.ErrMergeNotClaimed, BranchMergeRevertErrorCodeBranchNotMerged, "This branch has not been merged, so there is nothing to revert."},
	{command.ErrMergeIncomplete, BranchMergeRevertErrorCodeMergeIncomplete, "This merge did not finish. Finish the merge first, then revert it."},
	{command.ErrMergeAlreadyReverted, BranchMergeRevertErrorCodeMergeAlreadyReverted, "This merge has already been reverted."},
	{command.ErrMergeNothingToRevert, BranchMergeRevertErrorCodeMergeNothingToRevert, "Reverting this merge would change nothing."},
	{command.ErrMergeRevertUnsupported, BranchMergeRevertErrorCodeMergeRevertUnsupported, "This merge holds a change that can't be undone yet, so it can't be reverted. Nothing was changed."},
	{command.ErrMergeRevertConflicts, BranchMergeRevertErrorCodeMergeRevertConflicts, "Some records have been changed since the merge. Choose for each whether to revert it or keep it as it is now. Nothing was changed."},
	{command.ErrMergeRevertBlocked, BranchMergeRevertErrorCodeMergeRevertBlocked, "Reverting this merge would leave the tree inconsistent. Nothing was changed."},
	{command.ErrMergeRevertStale, BranchMergeRevertErrorCodeMergeRevertStale, "The tree changed while the revert was being planned. Nothing was changed; please try again."},
}

// revertRefusal returns the 409 body for an error that refuses a revert, with
// what plan says it is about.
func revertRefusal(err error, plan *command.RevertPlan) (BranchMergeRevertError, bool) {
	for _, r := range revertRefusals {
		if !errors.Is(err, r.err) {
			continue
		}
		out := BranchMergeRevertError{Code: r.code, Message: r.message}
		if plan == nil {
			return out, true
		}
		switch r.code {
		case BranchMergeRevertErrorCodeMergeRevertUnsupported:
			unsupported := make([]MergeRevertUnsupportedRecord, len(plan.Refused))
			for i, u := range plan.Refused {
				unsupported[i] = MergeRevertUnsupportedRecord{StreamId: u.StreamID, EntityType: u.EntityType, EntityName: u.EntityName, Reason: u.Reason}
			}
			out.Unsupported = &unsupported
		case BranchMergeRevertErrorCodeMergeRevertConflicts:
			conflicts := convertRevertConflicts(plan.Conflicts)
			out.Conflicts = &conflicts
		case BranchMergeRevertErrorCodeMergeRevertBlocked:
			blockers := convertRevertBlockers(plan.Blockers)
			out.Blockers = &blockers
		}
		return out, true
	}
	return BranchMergeRevertError{}, false
}

// revertBadRequest returns the 400 body for an error in the request itself.
func revertBadRequest(err error) (BadRequestJSONResponse, bool) {
	switch {
	case errors.Is(err, command.ErrUnknownResolution), errors.Is(err, command.ErrUnsupportedResolution):
		return BadRequestJSONResponse{Code: "invalid_resolution", Message: err.Error()}, true
	case errors.Is(err, command.ErrRevertReasonTooLong), errors.Is(err, domain.ErrResolutionRationaleTooLong):
		return BadRequestJSONResponse{Code: "validation_error", Message: err.Error()}, true
	}
	return BadRequestJSONResponse{}, false
}

// convertRevertResolutions turns the wire array into the command's map of
// decisions, and the rationales and states given with them. The same record
// twice is an error, whatever the two say.
func convertRevertResolutions(entries *[]MergeRevertResolutionEntry) (resolutions map[uuid.UUID]command.RevertResolution, rationales, states map[uuid.UUID]string, err error) {
	resolutions, rationales, states = map[uuid.UUID]command.RevertResolution{}, map[uuid.UUID]string{}, map[uuid.UUID]string{}
	if entries == nil {
		return resolutions, rationales, states, nil
	}
	for _, entry := range *entries {
		if _, duplicate := resolutions[entry.StreamId]; duplicate {
			return nil, nil, nil, fmt.Errorf("resolutions contains record %s more than once", entry.StreamId)
		}
		resolutions[entry.StreamId] = command.RevertResolution(entry.Resolution)
		if entry.Rationale != nil {
			rationales[entry.StreamId] = *entry.Rationale
		}
		if entry.State != nil {
			states[entry.StreamId] = *entry.State
		}
	}
	return resolutions, rationales, states, nil
}

func convertRevertRecords(records []command.RevertRecord) []MergeRevertRecord {
	out := make([]MergeRevertRecord, len(records))
	for i, r := range records {
		out[i] = MergeRevertRecord{
			StreamId: r.StreamID, EntityType: r.EntityType, EntityName: r.EntityName,
			Outcome: MergeRevertRecordOutcome(r.Outcome), Reason: strPtr(r.Reason),
		}
		if len(r.AddedTo) > 0 {
			out[i].AddedTo = &r.AddedTo
		}
	}
	return out
}

func convertRevertConflicts(conflicts []command.RevertConflict) []MergeRevertConflict {
	out := make([]MergeRevertConflict, len(conflicts))
	for i, c := range conflicts {
		out[i] = MergeRevertConflict{
			StreamId: c.StreamID, EntityType: c.EntityType, EntityName: c.EntityName,
			Reason: MergeRevertConflictReason(c.Reason), Detail: strPtr(c.Detail), State: c.State,
			SupportedResolutions: make([]MergeRevertResolution, len(c.SupportedResolutions)),
		}
		for j, r := range c.SupportedResolutions {
			out[i].SupportedResolutions[j] = MergeRevertResolution(r)
		}
		if len(c.Fields) > 0 {
			fields := make([]MergeRevertConflictField, len(c.Fields))
			for j, f := range c.Fields {
				fields[j] = MergeRevertConflictField{
					Field: f.Field, Label: f.Label,
					BeforeValue: nullIfNil(f.Before), AfterValue: nullIfNil(f.After), NowValue: nullIfNil(f.Now),
				}
			}
			out[i].Fields = &fields
		}
		if len(c.Attached) > 0 {
			attached := make([]MergeRevertAttachedRecord, len(c.Attached))
			for j, a := range c.Attached {
				attached[j] = MergeRevertAttachedRecord{StreamId: a.StreamID, EntityType: a.EntityType, EntityName: a.EntityName}
			}
			out[i].Attached = &attached
		}
	}
	return out
}

func convertRevertBlockers(blockers []command.RevertBlocker) []MergeRevertBlocker {
	out := make([]MergeRevertBlocker, len(blockers))
	for i := range blockers {
		b := &blockers[i]
		out[i] = MergeRevertBlocker{
			StreamId: b.StreamID, EntityType: b.EntityType, EntityName: b.EntityName,
			ReferencedId: b.ReferencedID, ReferencedType: b.ReferencedType, ReferencedName: b.ReferencedName,
			Kind: MergeRevertBlockerKind(b.Kind), Message: b.Message,
		}
	}
	return out
}
