package api

import (
	"context"
	"slices"

	"github.com/cacack/my-family/internal/repository"
)

// awaitingFilePageSize is the page size mediaAwaitingFile reads the whole list
// with.
const awaitingFilePageSize = 1000

// ListMediaAwaitingFile implements StrictServerInterface: the media items that
// show no file, across all owners (#1579).
func (ss *StrictServer) ListMediaAwaitingFile(ctx context.Context, request ListMediaAwaitingFileRequestObject) (ListMediaAwaitingFileResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	opts := repository.ListOptions{Limit: 20, BranchID: branchScopeID(branch)}
	if request.Params.Limit != nil {
		opts.Limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		opts.Offset = *request.Params.Offset
	}

	items, total, err := ss.mediaAwaitingFile(ctx, opts)
	if err != nil {
		return nil, err
	}
	names, err := ss.mediaOwnerNames(ctx, opts.BranchID, items)
	if err != nil {
		return nil, err
	}
	list := MediaAwaitingFileList{Items: make([]MediaAwaitingFile, len(items)), Total: total}
	for i, m := range items {
		list.Items[i] = MediaAwaitingFile{Media: convertMediaReadModelToGenerated(m), OwnerName: names[m.EntityID]}
	}
	return ListMediaAwaitingFile200JSONResponse(list), nil
}

// mediaAwaitingFile returns the page opts asks for of the items that show no
// file, and how many there are. The store knows the stored files only, so with
// a media library the whole list is read, and the items whose file is there are
// left out before it is paged.
func (ss *StrictServer) mediaAwaitingFile(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	list := ss.server.readStore.ListMediaAwaitingFile
	if ss.server.mediaLibrary != nil {
		all, err := repository.ListAllOn(ctx, opts.BranchID, awaitingFilePageSize, list)
		if err != nil {
			return nil, 0, err
		}
		ss.showLibraryContent(ctx, all)
		all = slices.DeleteFunc(all, func(m repository.MediaReadModel) bool { return m.HasContent })
		list = func(_ context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
			return repository.Page(all, opts.Offset, opts.Limit), len(all), nil
		}
	}
	items, total, err := list(ctx, opts)
	if err != nil {
		return nil, 0, err
	}
	// It clears the file size copied from an item the reader may not see.
	return items, total, repository.ShowGroupContent(ctx, ss.server.readStore, opts.BranchID, items)
}
