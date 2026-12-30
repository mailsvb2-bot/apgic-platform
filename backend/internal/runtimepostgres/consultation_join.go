package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// PrepareCommunicationJoin reads the canonical booked participant, current
// entitlement, versioned join policy and configured provider. Missing
// entitlements fail closed; readiness does not manufacture entitlement truth.
func (c *Checker) PrepareCommunicationJoin(ctx context.Context, bookingID, identityID, providerID, policyVersion, key string, now time.Time) (*communication.JoinPreparation, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("consultation storage unavailable")
	}
	// A single read snapshot avoids preparing a grant from different versions
	// of the booking, entitlement and provider route.
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	prepared, err := prepareCommunicationJoin(ctx, tx, bookingID, identityID, providerID, policyVersion, key, now)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return prepared, nil
}

func prepareCommunicationJoin(ctx context.Context, tx *sql.Tx, bookingID, identityID, providerID, policyVersion, key string, now time.Time) (*communication.JoinPreparation, error) {
	var state, clientID, specialistID, slotScope, providerStatus, providerKind, providerConfig, sessionState, boundProvider string
	var fallbackAuthorized, bothReady, ambiguousRoute bool
	var starts, ends time.Time
	var earlySeconds, lateSeconds, ttlSeconds int
	err := tx.QueryRowContext(ctx, `SELECT b.state,b.client_identity_id::text,bs.specialist_identity_id::text,
        bs.tenant_scope,b.starts_at,b.ends_at,COALESCE(ci.status,''),COALESCE(ci.provider_kind,''),COALESCE(ci.config_ref,''),
        COALESCE(p.join_early_seconds,0),COALESCE(p.join_late_seconds,0),COALESCE(p.max_credential_ttl_seconds,0),
        COALESCE(s.state,''),
        COALESCE(s.provider_instance_id::text,(
            SELECT a.provider_instance_id::text FROM communication_join_authorizations a
            WHERE a.booking_id=b.id AND a.decision='ALLOW' ORDER BY a.decided_at,a.id LIMIT 1
        ),''),
        s.id IS NULL AND (SELECT count(DISTINCT a.provider_instance_id)>1
            FROM communication_join_authorizations a WHERE a.booking_id=b.id AND a.decision='ALLOW'),
        EXISTS(SELECT 1 FROM consultation_recovery_decisions d
               WHERE d.session_id=s.id AND d.action='FALLBACK_PROVIDER'
                 AND d.target_provider_instance_id=$3::uuid AND d.decided_at<=$5),
        EXISTS(SELECT 1 FROM consultation_participant_readiness r
               WHERE r.booking_id=b.id AND r.identity_id=b.client_identity_id AND r.role='CLIENT')
        AND EXISTS(SELECT 1 FROM consultation_participant_readiness r
               WHERE r.booking_id=b.id AND r.identity_id=bs.specialist_identity_id AND r.role='SPECIALIST')
        FROM bookings b JOIN booking_slots bs ON bs.id=b.slot_id
        LEFT JOIN consultation_sessions s ON s.booking_id=b.id
        LEFT JOIN connector_instances ci ON ci.id=$3::uuid AND ci.capability_class='COMMUNICATION_PROVIDER'
        LEFT JOIN communication_access_policy_versions p ON p.version=$4
        WHERE b.id=$1::uuid AND (b.client_identity_id=$2::uuid OR bs.specialist_identity_id=$2::uuid)`, bookingID, identityID, providerID, policyVersion, now.UTC()).
		Scan(&state, &clientID, &specialistID, &slotScope, &starts, &ends, &providerStatus, &providerKind, &providerConfig,
			&earlySeconds, &lateSeconds, &ttlSeconds, &sessionState, &boundProvider, &ambiguousRoute, &fallbackAuthorized, &bothReady)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // missing and foreign bookings share the same hidden response
	}
	if err != nil {
		return nil, fmt.Errorf("load communication join policy: %w", err)
	}
	if providerStatus == "" || ttlSeconds <= 0 {
		return nil, communication.ErrRoomIssuerUnavailable
	}
	role := communication.RoleClient
	switch identityID {
	case clientID:
		role = communication.RoleClient
	case specialistID:
		role = communication.RoleSpecialist
	default:
		return nil, nil
	}
	deny := func(reason string) *communication.JoinPreparation {
		return &communication.JoinPreparation{Role: role, Decision: communication.JoinDecision{
			Decision: communication.Deny, ReasonCode: reason, PolicyVersion: policyVersion,
		}}
	}
	// The same immutable provider binding and durable fallback evidence used
	// by signed lifecycle admission also govern room credentials. Before a
	// session exists, the first committed grant binds both participants.
	if sessionState == "COMPLETED" || sessionState == "TECHNICAL_FAILURE" {
		return deny(communication.ReasonBookingNotJoinable), nil
	}
	if ambiguousRoute || (boundProvider != "" && boundProvider != providerID && !fallbackAuthorized) {
		return deny("COMM_JOIN_PROVIDER_ROUTE_MISMATCH"), nil
	}
	// Ready is not provider attendance; it only permits room preparation.
	if !bothReady {
		return deny("COMM_PARTICIPANTS_NOT_READY"), nil
	}
	var entitlementID, entitlementState, basisRef string
	var proofExpires time.Time
	err = tx.QueryRowContext(ctx, `SELECT id::text,state,basis_ref,expires_at
        FROM booking_access_entitlement_versions
        WHERE booking_id=$1::uuid AND identity_id=$2::uuid AND role=$3
          AND effective_from<=$4
        ORDER BY effective_from DESC,created_at DESC,id DESC LIMIT 1`,
		bookingID, identityID, string(role), now.UTC()).Scan(&entitlementID, &entitlementState, &basisRef, &proofExpires)
	if !errors.Is(err, sql.ErrNoRows) && err != nil {
		return nil, fmt.Errorf("read communication entitlement: %w", err)
	}
	// Paid live room access must be backed by a signed captured PSP event,
	// not a forged ledger row or an independently asserted entitlement.
	if slotScope == "specialist/live" && entitlementState == "ACTIVE" {
		var paymentVerified bool
		err = tx.QueryRowContext(ctx,
			"SELECT apgic_live_consultation_payment_authorized($1::uuid,$2,$3)",
			bookingID, basisRef, now.UTC()).Scan(&paymentVerified)
		if err != nil {
			return nil, fmt.Errorf("verify signed live consultation capture: %w", err)
		}
		if !paymentVerified {
			entitlementState = "REVOKED"
		}
	}
	decision, err := communication.AuthorizeJoin(
		communication.JoinRequest{IdentityID: identityID, Role: role, IdempotencyKey: key, Now: now.UTC()},
		communication.BookingAccess{BookingID: bookingID, State: booking.State(state),
			ClientIdentityID: clientID, SpecialistIdentityID: specialistID},
		communication.EntitlementProof{ID: entitlementID, BookingID: bookingID,
			IdentityID: identityID, Active: entitlementState == "ACTIVE", EvidenceRef: basisRef, ExpiresAt: proofExpires},
		communication.JoinWindow{OpensAt: starts.Add(-time.Duration(earlySeconds) * time.Second),
			ClosesAt: ends.Add(time.Duration(lateSeconds) * time.Second)},
		connector.Instance{ID: providerID, Capability: connector.CapabilityCommunication,
			ProviderKind: providerKind, ConfigRef: providerConfig, Status: connector.Status(providerStatus)},
		communication.JoinPolicy{Version: policyVersion, MaxCredentialTTL: time.Duration(ttlSeconds) * time.Second},
	)
	if err != nil {
		return nil, err
	}
	if decision.Decision == communication.Allow {
		decision.CredentialRequest.RoomContext = communication.BookingRoomContext{
			TenantScope: slotScope, ClientIdentityID: clientID, SpecialistIdentityID: specialistID,
			StartsAt: starts.UTC(), EndsAt: ends.UTC(),
			OpensAt:  starts.Add(-time.Duration(earlySeconds) * time.Second).UTC(),
			ClosesAt: ends.Add(time.Duration(lateSeconds) * time.Second).UTC(),
		}
		if !decision.CredentialRequest.RoomContext.ValidFor(identityID, role) {
			return deny("COMM_JOIN_AUTHORITY_CHANGED"), nil
		}
		// A public idempotency key already committed under a different
		// entitlement cannot be reassigned to a later authorization.
		var existingID, existingRole, existingProvider, existingPolicy string
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(entitlement_version_id::text,''),role,provider_instance_id::text,policy_version
            FROM communication_join_authorizations
            WHERE booking_id=$1::uuid AND identity_id=$2::uuid AND idempotency_key=$3`,
			bookingID, identityID, key).Scan(&existingID, &existingRole, &existingProvider, &existingPolicy)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("read prior communication authorization: %w", err)
		}
		if err == nil && (existingID != entitlementID || existingRole != string(role) || existingProvider != providerID || existingPolicy != policyVersion) {
			return deny("COMM_JOIN_AUTHORITY_CHANGED"), nil
		}
	}
	return &communication.JoinPreparation{Decision: decision, Role: role, EntitlementVersionID: entitlementID}, nil
}

// RecordCommunicationJoin is checked again by the pre-existing PostgreSQL
// guard in the same transaction. A revoked entitlement/cancelled booking can't
// be bypassed by a stale Prepare result. No raw join URI is stored.
func (c *Checker) RecordCommunicationJoin(ctx context.Context, bookingID, identityID, key string, prepared communication.JoinPreparation, grant communication.IssuedRoomGrant, now time.Time) error {
	if c == nil || c.db == nil || prepared.Decision.CredentialRequest == nil ||
		prepared.Decision.Decision != communication.Allow {
		return communication.ErrRoomGrantInvalid
	}
	request := prepared.Decision.CredentialRequest
	if grant.ProviderCredentialRef == "" || !grant.ExpiresAt.After(now) ||
		grant.ExpiresAt.After(request.ExpiresAt) || request.IdentityID != identityID ||
		request.BookingID != bookingID || request.IdempotencyKey != key || request.Scope != "ROOM_JOIN" ||
		request.ProviderInstanceID != prepared.Decision.ProviderInstanceID || request.Role != prepared.Role {
		return communication.ErrRoomGrantInvalid
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize the final canonical room decision with readiness, signed
	// lifecycle/recovery facts, and rescheduling, all of which lock the same
	// booked row. A concurrent first grant may also bind the provider route.
	var lockedID string
	if err := tx.QueryRowContext(ctx, "SELECT id::text FROM bookings WHERE id=$1::uuid FOR UPDATE", bookingID).Scan(&lockedID); err != nil {
		return err
	}
	current, err := prepareCommunicationJoin(ctx, tx, bookingID, identityID, prepared.Decision.ProviderInstanceID, prepared.Decision.PolicyVersion, key, now)
	if err != nil {
		return err
	}
	if current == nil || current.Decision.Decision != communication.Allow || current.Decision.CredentialRequest == nil ||
		current.Role != prepared.Role || current.EntitlementVersionID != prepared.EntitlementVersionID ||
		!current.Decision.CredentialRequest.RoomContext.Equal(request.RoomContext) ||
		grant.ExpiresAt.After(current.Decision.CredentialRequest.ExpiresAt) {
		return communication.ErrRoomGrantConflict
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO communication_join_authorizations(
        id,booking_id,identity_id,role,provider_instance_id,policy_version,
        entitlement_version_id,decision,reason_code,credential_scope,
        provider_credential_ref,credential_expires_at,idempotency_key,decided_at,provider_room_ref)
      VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5::uuid,$6,$7::uuid,
        'ALLOW','COMM_JOIN_ALLOWED','ROOM_JOIN',$8,$9,$10,$11,NULLIF($12,''))
      ON CONFLICT (booking_id,identity_id,idempotency_key) DO NOTHING`,
		id, bookingID, identityID, string(prepared.Role), prepared.Decision.ProviderInstanceID,
		prepared.Decision.PolicyVersion, prepared.EntitlementVersionID,
		grant.ProviderCredentialRef, grant.ExpiresAt, key, now.UTC(), grant.ProviderRoomRef)
	if err != nil {
		return fmt.Errorf("persist scoped communication authorization: %w", err)
	}
	var persistedRef, persistedPolicy, persistedProvider, persistedDecision, persistedEntitlement, persistedRole, persistedRoom string
	var persistedExpires time.Time
	err = tx.QueryRowContext(ctx, `SELECT provider_credential_ref,policy_version,
       provider_instance_id::text,decision,credential_expires_at,COALESCE(entitlement_version_id::text,''),role,COALESCE(provider_room_ref,'')
       FROM communication_join_authorizations
       WHERE booking_id=$1::uuid AND identity_id=$2::uuid AND idempotency_key=$3`,
		bookingID, identityID, key).Scan(&persistedRef, &persistedPolicy, &persistedProvider, &persistedDecision, &persistedExpires, &persistedEntitlement, &persistedRole, &persistedRoom)
	if err != nil {
		return fmt.Errorf("verify persisted communication join: %w", err)
	}
	if persistedRef != grant.ProviderCredentialRef || persistedRoom != grant.ProviderRoomRef || persistedPolicy != prepared.Decision.PolicyVersion ||
		persistedProvider != prepared.Decision.ProviderInstanceID || persistedDecision != "ALLOW" ||
		persistedEntitlement != prepared.EntitlementVersionID || persistedRole != string(prepared.Role) ||
		// PostgreSQL timestamptz stores microseconds, while Go time.Time can
		// carry nanoseconds. Preserve deterministic grant replay without
		// rejecting valid issued tokens on a sub-microsecond rounding difference.
		persistedExpires.Sub(grant.ExpiresAt) >= time.Microsecond ||
		persistedExpires.Sub(grant.ExpiresAt) <= -time.Microsecond {
		return communication.ErrRoomGrantConflict
	}
	return tx.Commit()
}
