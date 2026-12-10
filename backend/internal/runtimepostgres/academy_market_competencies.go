package runtimepostgres

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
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

func (c *Checker) AdminSetAcademyMarketCompetency(ctx context.Context, actor, version, topic, reason, code string, revoke bool, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(version) || key == ([32]byte{}) ||
		len(reason) < 3 || len(reason) > 500 || (topic != "anxiety" && topic != "sleep" && topic != "relationships" && topic != "career") {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "academy-market-competency/"+version); err != nil {
		return err
	}
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_course_versions v
		JOIN academy_courses c ON c.id=v.course_id
		WHERE v.id=$1::uuid AND c.author_id<>$2::uuid
		AND ($3::boolean OR (v.state='PUBLISHED' AND c.state='PUBLISHED')))`, version, actor, revoke).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	var result sql.Result
	action := "APPROVE"
	if revoke {
		action = "REVOKE"
		result, err = tx.ExecContext(ctx, `UPDATE academy_market_competencies SET revoked_at=clock_timestamp()
			WHERE version_id=$1::uuid AND topic_id=$2 AND revoked_at IS NULL`, version, topic)
	} else {
		result, err = tx.ExecContext(ctx, `INSERT INTO academy_market_competencies(version_id,topic_id,approval_ref)
			VALUES($1::uuid,$2,$3) ON CONFLICT(version_id,topic_id) DO NOTHING`, version, topic, "audit:"+id)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return specialist.ErrSlotConflict
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.academy.market.competency','apgic/platform-admin',$3,
		jsonb_build_object('action',$4::text,'topic',$5::text),$6,'academy-market-v1',$7)`,
		id, actor, version, action, topic, reason, "academy-market:"+id); err != nil {
		return err
	}
	return tx.Commit()
}
