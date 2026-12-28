package api

import (
	"context"
	"mime"
	"net/http"

	"github.com/cacack/my-family/internal/domain"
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
	ss.showLibraryContent(ctx, items)
	return nil
}

// showLibraryContent sets on each of items without content the content facts of
// its file in the media library, if it has one there.
func (ss *StrictServer) showLibraryContent(ctx context.Context, items []repository.MediaReadModel) {
	if ss.server.mediaLibrary == nil {
		return
	}
	paths := make([]string, len(items)) // "" finds no file
	for i := range items {
		if !items[i].HasContent {
			paths[i] = items[i].LibraryPath()
		}
	}
	files := ss.server.mediaLibrary.Find(ctx, paths)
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
	if ss.server.mediaLibrary == nil || len(media.FileData) > 0 || media.ContentHash != "" {
		return nil
	}
	file, content := ss.server.mediaLibrary.Open(ctx, media.LibraryPath())
	if file == nil {
		return nil
	}
	response := mediaDownload(file.MimeType, content, file.Size)
	_, download := response.(DownloadMedia200ApplicationoctetStreamResponse)
	return libraryFileResponse{DownloadMediaResponseObject: response, filename: file.Name, download: download}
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
