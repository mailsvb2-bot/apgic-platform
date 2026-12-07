package runtimepostgres

import (
	"context"
	"database/sql"
	"strings"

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
	if err = authorizePlatformAdminRead(ctx, tx, actor, "overview"); err != nil {
		return nil, err
	}
	var users, registered, specialists, organizations, slots, bookings, consultations, payments, refunds, deletions, outbox int64
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM identities i WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM account_email_credentials e WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM specialist_profiles p WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=p.identity_id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM organizations WHERE status='ACTIVE'),
		(SELECT count(*) FROM booking_slots s WHERE s.starts_at>now() AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=s.specialist_identity_id AND d.state<>'REQUESTED')),
		(SELECT count(*) FROM bookings WHERE state IN ('HELD','PENDING_PAYMENT','CONFIRMED')),
		(SELECT count(*) FROM consultation_sessions WHERE state IN ('SCHEDULED','READY','IN_PROGRESS','RECOVERING')),
		(SELECT count(*) FROM payment_attempts WHERE state IN ('CREATED','SENT','PENDING','AMBIGUOUS')),
		(SELECT count(*) FROM refund_requests WHERE state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS')),
		(SELECT count(*) FROM delete_account_requests WHERE state NOT IN ('COMPLETED','PARTIALLY_RETAINED_WITH_REASON')),
		(SELECT count(*) FROM outbox_events WHERE delivery_status='PENDING')`).Scan(&users, &registered, &specialists, &organizations, &slots, &bookings, &consultations, &payments, &refunds, &deletions, &outbox)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]int64{
		"users": users, "registered_users": registered, "specialists": specialists, "organizations": organizations,
		"future_slots": slots, "active_bookings": bookings, "active_consultations": consultations,
		"pending_payments": payments, "pending_refunds": refunds, "pending_deletions": deletions,
		"pending_events": outbox,
	}, nil
}

// SetPlatformAdminGrant is an out-of-band operator operation, not a public API.
func (c *Checker) SetPlatformAdminGrant(ctx context.Context, actor, approver, approval string, revoke bool) error {
	if !financeUUIDPattern.MatchString(actor) || strings.TrimSpace(approver) == "" || strings.TrimSpace(approval) == "" {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	action := "GRANT"
	var result sql.Result
	if revoke {
		action = "REVOKE"
		result, err = tx.ExecContext(ctx, `UPDATE platform_admin_grants
			SET revoked_at=GREATEST(clock_timestamp(),granted_at+interval '1 microsecond')
			WHERE identity_id=$1::uuid AND revoked_at IS NULL`, actor)
	} else {
		result, err = tx.ExecContext(ctx, `INSERT INTO platform_admin_grants
			(id,identity_id,granted_by,approval_ref)
			SELECT $1::uuid,i.id,$3,$4 FROM identities i WHERE i.id=$2::uuid
			AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')
			AND NOT apgic_account_restricted(i.id)`,
			id, actor, approver, approval)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return specialist.ErrOfferNotAuthorized
	}
	auditID, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.authority','apgic/platform-admin',$3,
		jsonb_build_object('action',$4::text),$5,'platform-admin-v1',$6)`,
		auditID, approver, actor, action, approval, "platform-admin:"+auditID); err != nil {
		return err
	}
	return tx.Commit()
}

// authorizePlatformAdminRead serializes grant revocation and records the resource accessed.
func authorizePlatformAdminRead(ctx context.Context, tx *sql.Tx, actor, resource string) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return err
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants
		WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now()
		AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d
			WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	decision := "DENY"
	if allowed {
		decision = "ALLOW"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.read','apgic/platform-admin',$5,
		jsonb_build_object('decision',$3::text),$3,'platform-admin-v1',$4)`,
		id, actor, decision, "platform-admin:"+id, resource); err != nil {
		return err
	}
	if !allowed {
		if err = tx.Commit(); err != nil {
			return err
		}
		return specialist.ErrOfferNotAuthorized
	}
	return nil
}
