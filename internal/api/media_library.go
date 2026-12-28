package api

import (
	"context"
	"mime"
	"net/http"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/repository"
)

// An imported item that stores no file, nor its group, shows the file its
// GEDCOM path names in the media library (ADR-020 §7). The library is asked
// only about items the privacy store returned, by their original path
// (MediaReadModel.LibraryPath), and its answer is added here, on top of the
// store's: HasContent below the API still means a stored file, so that one can
// be attached.

// showMediaContent sets on each of items the content facts of the file it
// shows: its own, else its group's (repository.ShowGroupContent, #1868), else
// the media library's.
func (ss *StrictServer) showMediaContent(ctx context.Context, branchID domain.BranchID, items []repository.MediaReadModel) error {
	if err := repository.ShowGroupContent(ctx, ss.server.readStore, branchID, items); err != nil {
		return err
	}
	if ss.server.mediaLibrary != nil {
		files, _ := ss.server.mediaLibrary.Find(ctx, libraryPaths(items))
		showLibraryFiles(items, files)
	}
	return nil
}

// libraryPaths returns the path to look each of items up by in the media
// library, "" for one that has content.
func libraryPaths(items []repository.MediaReadModel) []string {
	paths := make([]string, len(items)) // "" finds no file
	for i := range items {
		if !items[i].HasContent {
			paths[i] = items[i].LibraryPath(0)
		}
	}
	return paths
}

// showLibraryFiles sets on each of items the content facts of its file among
// files, those the media library found for libraryPaths(items).
func showLibraryFiles(items []repository.MediaReadModel, files []*medialibrary.File) {
	for i := range items {
		m, file := &items[i], files[i]
		if file == nil {
			continue
		}
		m.HasContent, m.HasThumbnail, m.FromLibrary = true, file.HasThumbnail, true
		m.MimeType, m.Filename, m.FileSize = file.MimeType, file.Name, file.Size
	}
}

// libraryDownload is the response that streams the library's file for media, as
// mediaWithContent returned it, or nil when media shows a stored file or the
// library has none for it.
func (ss *StrictServer) libraryDownload(ctx context.Context, media *repository.MediaReadModel) DownloadMediaResponseObject {
	if len(media.FileData) > 0 || media.ContentHash != "" {
		return nil
	}
	return ss.openLibraryFile(ctx, media.LibraryPath(0))
}

// openLibraryFile is the response that streams the library's file at path, a
// MediaReadModel.LibraryPath, or nil when there is none.
func (ss *StrictServer) openLibraryFile(ctx context.Context, path string) DownloadMediaResponseObject {
	if ss.server.mediaLibrary == nil {
		return nil
	}
	file, content := ss.server.mediaLibrary.Open(ctx, path)
	if file == nil {
		return nil
	}
	response := mediaDownload(file.MimeType, content, file.Size)
	_, download := response.(DownloadMedia200ApplicationoctetStreamResponse)
	return libraryFileResponse{DownloadMediaResponseObject: response, filename: file.Name, download: download}
}

// The files of an item after its first (#2250) are only ever the media
// library's: a file is stored for the first alone. A request names one by its
// position in the item's files, counted from 1, never by its path.

// isLaterFile reports whether the file parameter of a request names another
// file than the item's first, which is what an item shows without it.
func isLaterFile(position *MediaFilePosition) bool { return position != nil && *position != 1 }

// laterFilePath returns the MediaReadModel.LibraryPath of the file at position
// of the media item id as branchID shows it. found is false when there is no
// such item, or it has no such file.
func (ss *StrictServer) laterFilePath(ctx context.Context, branchID domain.BranchID, id uuid.UUID, position int) (path string, found bool, err error) {
	media, err := ss.server.readStore.GetMedia(ctx, branchID, id)
	if err != nil || media == nil || position < 1 || position > len(media.Files) {
		return "", false, err
	}
	return media.LibraryPath(position - 1), true, nil
}

// showFileContents sets on each of files, those of media as mediaShown
// returned it, whether it has content and what it is. A file the library did not
// answer for in time is left without: with dozens of them on a slow share, that
// one is not there would be a guess. It is for one item, not a list, as each
// file is looked up in the library.
func (ss *StrictServer) showFileContents(ctx context.Context, media *repository.MediaReadModel, files []MediaFile) {
	if len(files) == 0 {
		return
	}
	show := func(f *MediaFile, hasContent, hasThumbnail bool, mimeType, filename string, size int64) {
		f.HasContent = &hasContent
		if hasContent {
			f.HasThumbnail, f.MimeType, f.Filename, f.FileSize = &hasThumbnail, &mimeType, &filename, &size
		}
	}
	show(&files[0], media.HasContent, media.HasThumbnail, media.MimeType, media.Filename, media.FileSize)
	later := files[1:]
	found, timedOut := make([]*medialibrary.File, len(later)), make([]bool, len(later))
	if ss.server.mediaLibrary != nil && len(later) > 0 {
		paths := make([]string, len(later))
		for i := range later {
			paths[i] = media.LibraryPath(i + 1)
		}
		found, timedOut = ss.server.mediaLibrary.Find(ctx, paths)
	}
	for i, file := range found {
		if timedOut[i] {
			continue
		}
		if file == nil {
			file = &medialibrary.File{}
		}
		show(&later[i], found[i] != nil, file.HasThumbnail, file.MimeType, file.Name, file.Size)
	}
}

// libraryFileResponse sends a file of the media library, which no upload check
// has passed: the browser may not guess another type for it, and saves one of a
// type an upload does not accept.
type libraryFileResponse struct {
	DownloadMediaResponseObject
	filename string
	download bool
}

func (r libraryFileResponse) VisitDownloadMediaResponse(w http.ResponseWriter) error {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.download {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": r.filename}))
	}
	return r.DownloadMediaResponseObject.VisitDownloadMediaResponse(w)
}
