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

// OrganizerPage includes private event states only within the confirmed owner scope.
// PageLimit is echoed to distinguish an actual bounded response from older nodes.
type OrganizerPage struct {
	IdentityID     string  `json:"identity_id"`
	OrganizationID string  `json:"organization_id"`
	Events         []Event `json:"events"`
	PageLimit      int     `json:"page_limit"`
	NextCursor     string  `json:"next_cursor,omitempty"`
}
