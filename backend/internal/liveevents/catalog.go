package liveevents

import "regexp"

var catalogCursor = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidCatalogCursor(value string) bool { return catalogCursor.MatchString(value) }

// CatalogPage contains only public currently available events, in canonical
// chronological order. Cursor is a visible event identity, not an offset.
type CatalogPage struct {
	Events     []Event `json:"events"`
	NextCursor string  `json:"next_cursor,omitempty"`
}
