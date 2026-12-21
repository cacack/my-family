package api

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// viewerShapedRoutes are the routes whose answer depends on who asks under
// the same URL: a media item's bytes, and what the server says about itself.
var viewerShapedRoutes = map[string]bool{
	routeKey(http.MethodGet, apiBase+"/media/:id/content"):   true,
	routeKey(http.MethodGet, apiBase+"/media/:id/thumbnail"): true,
	routeKey(http.MethodGet, apiBase+"/about"):               true,
}

// noStoreViewerShaped tells the browser never to keep these answers (#1578).
// Whether an item may be shown, or which build details (#2112) are, depends on
// who asks, and the owner's preview (#1413) changes who that is within one
// page, with the same URLs, so a kept copy could show the previewed principal
// the owner's answer, or the reverse. It also keeps an item marked private
// from being shown from a cache after.
func noStoreViewerShaped(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if viewerShapedRoutes[routeKey(c.Request().Method, c.Path())] {
			c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
		}
		return next(c)
	}
}
