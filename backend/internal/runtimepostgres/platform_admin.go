package runtimepostgres

import (
	"context"
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// PlatformAdminOverview returns aggregate operational data only, never personal
// records, payment credentials, consultation content or provider secrets.
func (c *Checker) PlatformAdminOverview(ctx context.Context, actor string) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return nil, err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants
		WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now()
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d
			WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return nil, err
	}
	id, err := persistentid.New()
	if err != nil {
		return nil, err
	}
	decision := "DENY"
	if allowed {
		decision = "ALLOW"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.overview','apgic/platform-admin','overview',
		jsonb_build_object('decision',$3::text),$3,'platform-admin-v1',$4)`,
		id, actor, decision, "platform-admin:"+id); err != nil {
		return nil, err
	}
	if !allowed {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, specialist.ErrOfferNotAuthorized
	}
	var users, specialists, organizations, slots, bookings, consultations, payments, refunds, deletions, outbox int64
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM identities i WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM specialist_profiles p WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=p.identity_id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM organizations WHERE status='ACTIVE'),
		(SELECT count(*) FROM booking_slots s WHERE s.starts_at>now() AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=s.specialist_identity_id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM bookings WHERE state IN ('HELD','PENDING_PAYMENT','CONFIRMED')),
		(SELECT count(*) FROM consultation_sessions WHERE state IN ('SCHEDULED','READY','IN_PROGRESS','RECOVERING')),
		(SELECT count(*) FROM payment_attempts WHERE state IN ('CREATED','SENT','PENDING','AMBIGUOUS')),
		(SELECT count(*) FROM refund_requests WHERE state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS')),
		(SELECT count(*) FROM delete_account_requests WHERE state NOT IN ('COMPLETED','PARTIALLY_RETAINED_WITH_REASON')),
		(SELECT count(*) FROM outbox_events WHERE delivery_status='PENDING')`).Scan(&users, &specialists, &organizations, &slots, &bookings, &consultations, &payments, &refunds, &deletions, &outbox)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]int64{
		"users": users, "specialists": specialists, "organizations": organizations,
		"future_slots": slots, "active_bookings": bookings, "active_consultations": consultations,
		"pending_payments": payments, "pending_refunds": refunds, "pending_deletions": deletions,
		"pending_events": outbox,
	}, nil
}
