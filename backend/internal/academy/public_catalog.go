package academy

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type PublicCourseCatalogPage struct {
	Courses     []Course `json:"courses"`
	NextCursor  string   `json:"next_cursor,omitempty"`
	AfterCursor string   `json:"after_cursor,omitempty"`
	SearchQuery string   `json:"search_query,omitempty"`
}

var publicCatalogCursor = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.[0-9a-f]{64}$`)
var publicCourseID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidPublicCatalogCursor(v string) bool { return publicCatalogCursor.MatchString(v) }
func ValidPublicCourseID(v string) bool      { return publicCourseID.MatchString(v) }

// Normalize only the public search term; an empty search is the original catalog.
// Keep spelling in the returned query and bind pagination to that normalized term.
func NormalizePublicCatalogQuery(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 100 {
		return "", false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return value, true
}
