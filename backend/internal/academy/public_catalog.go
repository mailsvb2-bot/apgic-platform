package academy

import "regexp"

type PublicCourseCatalogPage struct {
	Courses     []Course `json:"courses"`
	NextCursor  string   `json:"next_cursor,omitempty"`
	AfterCursor string   `json:"after_cursor,omitempty"`
}

var publicCatalogCursor = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.[0-9a-f]{64}$`)
var publicCourseID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidPublicCatalogCursor(v string) bool { return publicCatalogCursor.MatchString(v) }
func ValidPublicCourseID(v string) bool      { return publicCourseID.MatchString(v) }
