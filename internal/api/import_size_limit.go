package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/labstack/echo/v4"
)

// gedcomImportFormOverhead is what a GEDCOM import's multipart body may carry
// besides the file: its part headers and boundaries.
const gedcomImportFormOverhead = 64 << 10

// limitGedcomImportBody bounds the body of both GEDCOM import endpoints to
// GEDCOM_MAX_IMPORT_MB plus the form's overhead, before either reads the
// multipart form (#2116). Decoding takes many times the file's size, so an
// unbounded upload could exhaust the server's memory. A body that declares a
// larger Content-Length is refused unread; one that does not is cut off where
// it passes the bound, and the handler refuses it with 413. Registered on the
// Echo instance, because the generated strict route is registered there and
// its wrapper opens the multipart reader before the handler runs.
func (s *Server) limitGedcomImportBody(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if _, isImport := importRoutePaths[c.Path()]; !isImport || c.Request().Method != http.MethodPost {
			return next(c)
		}
		limit := s.config.GedcomMaxImportSize()
		bodyLimit := limit + gedcomImportFormOverhead
		req := c.Request()
		if req.ContentLength > bodyLimit {
			return c.JSON(http.StatusRequestEntityTooLarge, gedcomTooLargeBody(limit))
		}
		req.Body = http.MaxBytesReader(c.Response(), req.Body, bodyLimit)
		return next(c)
	}
}

// gedcomTooLargeBody is the 413 body for a GEDCOM file over limit bytes.
func gedcomTooLargeBody(limit int64) Error {
	body, _ := fileTooLargeBody(&fileTooLargeError{limit: limit})
	return body
}

// bodyTooLarge reports whether err is the request body passing the bound
// limitGedcomImportBody set.
func bodyTooLarge(err error) bool {
	var maxBytes *http.MaxBytesError
	return errors.As(err, &maxBytes)
}

// cappedImportReader reads an uploaded GEDCOM file and fails with a
// *fileTooLargeError once the file passes limit bytes or the request body
// passes its bound. The importer refuses a file it could not read to the end,
// wrapping the error, so nothing of an oversize file is imported.
type cappedImportReader struct {
	r     io.Reader
	limit int64
	read  int64
}

func (c *cappedImportReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	if c.read > c.limit || bodyTooLarge(err) {
		return n, &fileTooLargeError{limit: c.limit}
	}
	return n, err
}
