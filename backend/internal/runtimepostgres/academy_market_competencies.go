package runtimepostgres

import (
	"context"
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
)

// academyMarketLearningOptionsTx resolves only independently mapped, current
// published curricula. Enrollment and professional eligibility retain their
// existing owners. No title matching, grants, or payment side effects occur.
func academyMarketLearningOptionsTx(ctx context.Context, tx *sql.Tx, topic string) ([]marketcell.LearningOption, error) {
	out := make([]marketcell.LearningOption, 0)
	if err := academyConfigureLearnerVideoRelease(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.id::text,v.id::text,v.title_snapshot
		FROM academy_market_competencies m
		JOIN academy_course_versions v ON v.id=m.version_id
		JOIN academy_courses c ON c.id=v.course_id
		JOIN products p ON p.id=c.product_id
		JOIN commerce_product_access_terms t ON t.product_id=p.id
		WHERE m.topic_id=$1 AND m.approved_at<=now() AND m.revoked_at IS NULL
		AND c.state='PUBLISHED' AND v.state='PUBLISHED' AND p.status='PUBLISHED'
		AND v.version_no=(SELECT max(n.version_no) FROM academy_course_versions n
			WHERE n.course_id=c.id AND n.state='PUBLISHED')
		AND apgic_product_scope_active(p.id) AND academy_video_learner_delivery_ready(v.id)
		AND ((t.access_mode='FREE' AND t.price_minor=0) OR (t.access_mode='PAID' AND t.price_minor>0))
		ORDER BY c.id LIMIT 10`, topic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item marketcell.LearningOption
		if err = rows.Scan(&item.CourseID, &item.VersionID, &item.Title); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
