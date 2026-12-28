package api

import (
	"context"
	"math"
	"slices"

	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/repository"
)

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
	// No request validator enforces the spec's bounds, so hold them to it
	// (limit 1-100, offset from 0).
	opts.Limit = min(max(opts.Limit, 1), 100)
	opts.Offset = max(opts.Offset, 0)

	items, total, complete, err := ss.mediaAwaitingFile(ctx, opts)
	if err != nil {
		return nil, err
	}
	names, err := ss.mediaOwnerNames(ctx, opts.BranchID, items)
	if err != nil {
		return nil, err
	}
	list := MediaAwaitingFileList{Items: make([]MediaAwaitingFile, len(items)), Total: total, LibraryTimedOut: !complete}
	for i, m := range items {
		list.Items[i] = MediaAwaitingFile{Media: convertMediaReadModelToGenerated(m), OwnerName: names[m.EntityID]}
	}
	return ListMediaAwaitingFile200JSONResponse(list), nil
}

// mediaAwaitingFile returns the page opts asks for of the items that show no
// file, and how many there are. The store knows the stored files only, so with
// a media library the whole list is read, and the items whose file is there are
// left out before it is paged. complete is false when the library did not answer
// for all of them, so that some may be listed that have a file there.
func (ss *StrictServer) mediaAwaitingFile(ctx context.Context, opts repository.ListOptions) (items []repository.MediaReadModel, total int, complete bool, err error) {
	list, complete := ss.server.readStore.ListMediaAwaitingFile, true
	if ss.server.mediaLibrary != nil {
		// In one page: the store works out the whole list for each.
		all, _, err := list(ctx, repository.ListOptions{Limit: math.MaxInt32, BranchID: opts.BranchID})
		if err != nil {
			return nil, 0, false, err
		}
		var files []*medialibrary.File
		files, complete = ss.server.mediaLibrary.FindAll(ctx, libraryPaths(all))
		showLibraryFiles(all, files)
		all = slices.DeleteFunc(all, func(m repository.MediaReadModel) bool { return m.HasContent })
		list = func(_ context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
			return repository.Page(all, opts.Offset, opts.Limit), len(all), nil
		}
	}
	items, total, err = list(ctx, opts)
	if err != nil {
		return nil, 0, false, err
	}
	// It clears the file size copied from an item the reader may not see.
	return items, total, complete, repository.ShowGroupContent(ctx, ss.server.readStore, opts.BranchID, items)
}
