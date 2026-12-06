package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// AdminChangeUnusedSlot requires both platform authority and a fresh specialist
// moderator possession proof. The actual slot change uses the same transaction
// and mutation owner as self-service. Booked or historically used slots cannot
// be changed here.
func (c *Checker) AdminChangeUnusedSlot(ctx context.Context, actor, slotID, code, reason string, start, end *time.Time, key [32]byte, now time.Time) error {
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(slotID) || len(strings.TrimSpace(reason)) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT specialist_identity_id::text FROM booking_slots WHERE id=$1::uuid AND tenant_scope='specialist/live'`, slotID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	first, second := actor, owner
	if first > second {
		first, second = second, first
	}
	for _, identity := range []string{first, second} {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", identity); err != nil {
			return err
		}
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=$1::uuid
		AND revoked_at IS NULL AND granted_at<=now())
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN ($1::uuid,$2::uuid) AND state<>'REQUESTED')`, actor, owner).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	var grant string
	var ciphertext []byte
	var last int64
	var failures int
	var locked sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT id::text,encrypted_factor,last_accepted_step,failure_count,locked_until
		FROM specialist_moderator_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now() FOR UPDATE`, actor).Scan(&grant, &ciphertext, &last, &failures, &locked)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (len(ciphertext) == 0 || (locked.Valid && locked.Time.After(now)))) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	secret, err := financeMFADecrypt(key, "specialist-moderation:"+grant, ciphertext)
	if err != nil {
		return specialist.ErrOfferNotAuthorized
	}
	if locked.Valid {
		failures = 0
	}
	step := financeMFAMatch(secret, code, now, last)
	if step < 0 {
		failures++
		var until any
		if failures >= 5 {
			failures = 5
			until = now.Add(15 * time.Minute).UTC()
		}
		if _, err = tx.ExecContext(ctx, `UPDATE specialist_moderator_grants SET failure_count=$2,locked_until=$3 WHERE id=$1::uuid`, grant, failures, until); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return specialist.ErrOfferNotAuthorized
	}
	if _, err = tx.ExecContext(ctx, `UPDATE specialist_moderator_grants SET last_accepted_step=$2,failure_count=0,locked_until=NULL WHERE id=$1::uuid`, grant, step); err != nil {
		return err
	}
	if err = changeUnusedSlotTx(ctx, tx, owner, slotID, start, end); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	action := "DELETE_UNUSED"
	if start != nil {
		action = "MOVE_UNUSED"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.slot.change','apgic/platform-admin',$3,
		jsonb_build_object('action',$4::text,'starts_at',$5::timestamptz,'ends_at',$6::timestamptz),$7,'platform-admin-v1',$8)`,
		id, actor, slotID, action, start, end, reason, "platform-admin:"+id); err != nil {
		return err
	}
	return tx.Commit()
}
