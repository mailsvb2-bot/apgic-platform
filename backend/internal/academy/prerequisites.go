package academy

// VersionPrerequisite is a versioned educational rule, not a commerce grant.
type VersionPrerequisite struct {
	CourseID  string `json:"course_id"`
	VersionID string `json:"version_id"`
	Title     string `json:"title"`
	VersionNo int    `json:"version_no"`
}

type AuthorPrerequisites struct {
	IdentityID string                `json:"identity_id"`
	CourseID   string                `json:"course_id"`
	VersionID  string                `json:"version_id"`
	State      string                `json:"state"`
	Revision   string                `json:"revision"`
	Required   []VersionPrerequisite `json:"required"`
	Options    []VersionPrerequisite `json:"options"`
	NextCursor string                `json:"next_cursor,omitempty"`
}

type AuthorPrerequisiteChange struct {
	ExpectedRevision      string `json:"expected_revision"`
	PrerequisiteVersionID string `json:"prerequisite_version_id"`
	Action                string `json:"action"`
}
