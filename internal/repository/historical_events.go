package repository

import (
	"bytes"
	"cmp"
	"slices"
)

// SortHistoricalEvents orders user-entered historical events as
// ListHistoricalEvents returns them: by start year, then last year, then ID,
// the order of the bundled set (ADR-012 §2) and of the SQL stores' ORDER BY.
func SortHistoricalEvents(events []HistoricalEventReadModel) {
	slices.SortFunc(events, func(a, b HistoricalEventReadModel) int {
		return cmp.Or(
			cmp.Compare(a.StartYear, b.StartYear),
			cmp.Compare(a.LastYear(), b.LastYear()),
			bytes.Compare(a.ID[:], b.ID[:]),
		)
	})
}
