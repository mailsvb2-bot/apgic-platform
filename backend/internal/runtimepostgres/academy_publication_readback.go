package runtimepostgres

import (
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// AcademyPublicationState observes only the exact existing Academy version.
// It never grants access, reattests rights or changes Commerce publication.
func (c *Checker) AcademyPublicationState(actor, courseID, versionID string) (string, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(versionID) {
		return "", academy.ErrInvalid
	}
	if c == nil || c.db == nil {
		return "", academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	var allowed bool
	var state string
	err := c.db.QueryRowContext(ctx, `SELECT v.state, NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED')
 FROM academy_courses c JOIN academy_course_versions v ON v.course_id=c.id
 WHERE c.author_id=$1::uuid AND c.id=$2::uuid AND v.id=$3::uuid`, actor, courseID, versionID).Scan(&state, &allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", academy.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", academy.ErrDenied
	}
	return state, nil
}
