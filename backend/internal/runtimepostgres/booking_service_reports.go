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

// SubmitBookingServiceReport records a client allegation, never a confirmed
// safety incident. Booking ownership is derived inside the transaction.
func (c *Checker) SubmitBookingServiceReport(ctx context.Context, actor, bookingID, kind string) (string, error) {
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(bookingID) ||
		(kind != "COMPLAINT" && kind != "SAFETY_REPORT" && kind != "TECHNICAL_FAILURE") {
		return "", specialist.ErrFeedbackInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return "", err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(`+bookingServiceReportScopeSQL+`)`, bookingID, actor).Scan(&allowed)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", specialist.ErrFeedbackNotEligible
	}
	if kind == "TECHNICAL_FAILURE" {
		if _, err = tx.ExecContext(ctx, `SELECT id FROM bookings WHERE id=$1::uuid FOR UPDATE`, bookingID); err != nil {
			return "", err
		}
		err = tx.QueryRowContext(ctx, `SELECT apgic_booking_technical_report_eligible($1::uuid) OR EXISTS(SELECT 1 FROM booking_service_reports r WHERE booking_id=$1::uuid AND kind='TECHNICAL_FAILURE' AND COALESCE(to_jsonb(r)->>'reporter_role','CLIENT')='CLIENT')`, bookingID).Scan(&allowed)
		if err != nil {
			return "", err
		}
		if !allowed {
			return "", specialist.ErrFeedbackNotEligible
		}
		var previous string
		err = tx.QueryRowContext(ctx, `SELECT id::text FROM booking_service_reports r WHERE booking_id=$1::uuid AND kind='TECHNICAL_FAILURE' AND COALESCE(to_jsonb(r)->>'reporter_role','CLIENT')='CLIENT'`, bookingID).Scan(&previous)
		if err == nil {
			return previous, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	id, err := persistentid.New()
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_service_reports(id,booking_id,kind)
		VALUES($1::uuid,$2::uuid,$3) ON CONFLICT DO NOTHING`, id, bookingID, kind); err != nil {
		return "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM booking_service_reports r
		WHERE booking_id=$1::uuid AND kind=$2 AND COALESCE(to_jsonb(r)->>'reporter_role','CLIENT')='CLIENT'`, bookingID, kind).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", specialist.ErrFeedbackNotEligible
	}
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// The bridge reads only CLIENT receipts even after schema 204 adds a role.
// Untargeted conflict handling preserves writes under both unique-key shapes.
// A single owner scope for writes and receipt reads. Restricted accounts and
// deletion-in-progress cannot retrieve reports through a historical booking.
const bookingServiceReportScopeSQL = `SELECT b.id FROM bookings b
 JOIN booking_slots s ON s.id=b.slot_id
 WHERE b.id=$1::uuid AND b.client_identity_id=$2::uuid
 AND s.tenant_scope='specialist/live'
 AND b.state IN ('CONFIRMED','COMPLETED','NO_SHOW','CANCELLED')
 AND NOT apgic_account_restricted($2::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests
 WHERE identity_id=$2::uuid AND state<>'REQUESTED')`

func (c *Checker) ReadBookingServiceReports(ctx context.Context, actor, bookingID string) (specialist.BookingServiceReportView, error) {
	view := specialist.BookingServiceReportView{IdentityID: actor, BookingID: bookingID, ReporterRole: "CLIENT", Reports: []specialist.BookingServiceReport{}}
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(bookingID) {
		return view, specialist.ErrFeedbackInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `SELECT r.id::text,r.kind,COALESCE(d.outcome,'RECEIVED'),r.created_at,d.decided_at,apgic_booking_technical_report_eligible(owned.id)
 FROM (`+bookingServiceReportScopeSQL+`) owned
 LEFT JOIN booking_service_reports r ON r.booking_id=owned.id
 AND COALESCE(to_jsonb(r)->>'reporter_role','CLIENT')='CLIENT'
 LEFT JOIN booking_service_report_decisions d ON d.report_id=r.id
 ORDER BY r.created_at,r.id`, bookingID, actor)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		found = true
		var id, kind sql.NullString
		var state string
		var created, decided sql.NullTime
		if err = rows.Scan(&id, &kind, &state, &created, &decided, &view.TechnicalFailureEligible); err != nil {
			return view, err
		}
		if !id.Valid {
			continue
		}
		report := specialist.BookingServiceReport{ID: id.String, Kind: kind.String, State: state, CreatedAt: created.Time.UTC()}
		if decided.Valid {
			at := decided.Time.UTC()
			report.DecidedAt = &at
		}
		view.Reports = append(view.Reports, report)
	}
	if err = rows.Err(); err != nil {
		return view, err
	}
	if !found {
		return view, specialist.ErrFeedbackNotEligible
	}
	return view, nil
}

func (c *Checker) ReviewBookingServiceReport(ctx context.Context, actor, reportID, outcome, reason, code string, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(reportID) ||
		(outcome != "CONFIRMED" && outcome != "NOT_CONFIRMED") || len(reason) < 3 || len(reason) > 500 || key == ([32]byte{}) {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "booking-service-report/"+reportID); err != nil {
		return err
	}
	var independent bool
	err = tx.QueryRowContext(ctx, `SELECT b.client_identity_id<>$2::uuid AND s.specialist_identity_id<>$2::uuid
		FROM booking_service_reports r JOIN bookings b ON b.id=r.booking_id
		JOIN booking_slots s ON s.id=b.slot_id WHERE r.id=$1::uuid FOR UPDATE OF r`, reportID, actor).Scan(&independent)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !independent) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	var reviewed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM booking_service_report_decisions WHERE report_id=$1::uuid)`, reportID).Scan(&reviewed); err != nil {
		return err
	}
	if reviewed {
		return specialist.ErrSlotConflict
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	auditID, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.booking.report.review','apgic/platform-admin',$3,
		jsonb_build_object('outcome',$4::text),$5,'booking-service-review-v1',$6)`,
		auditID, actor, reportID, outcome, reason, "booking-report:"+auditID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_service_report_decisions(report_id,audit_id,outcome)
		VALUES($1::uuid,$2::uuid,$3)`, reportID, auditID, outcome); err != nil {
		return err
	}
	return tx.Commit()
}

// ReviewBookingServiceCoverage records a separate independent review of the
// complete report source set, including documented follow-up when no report exists.
func (c *Checker) ReviewBookingServiceCoverage(ctx context.Context, actor, bookingID, documentRef, reason, code string, key [32]byte, now time.Time) error {
	documentRef, reason = strings.TrimSpace(documentRef), strings.TrimSpace(reason)
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(bookingID) ||
		len(documentRef) < 10 || len(documentRef) > 500 || len(reason) < 10 || len(reason) > 500 || key == ([32]byte{}) {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "booking-coverage/"+bookingID); err != nil {
		return err
	}
	var source []byte
	err = tx.QueryRowContext(ctx, `SELECT s.source_set FROM booking_service_report_source_sets s
		JOIN bookings b ON b.id=s.booking_id JOIN booking_slots sl ON sl.id=b.slot_id
		WHERE s.booking_id=$1::uuid AND s.resolved AND b.client_identity_id<>$2::uuid
		AND sl.specialist_identity_id<>$2::uuid FOR UPDATE OF b`, bookingID, actor).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrFeedbackNotEligible
	}
	if err != nil {
		return err
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.booking.coverage.review','apgic/platform-admin',$3,
		jsonb_build_object('document_ref',$4::text),$5,'booking-service-coverage-v1',$6)`,
		id, actor, "booking-coverage/"+bookingID, documentRef, reason, "booking-coverage:"+id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_service_coverage_reviews(id,booking_id,source_set,document_ref)
		VALUES($1::uuid,$2::uuid,$3::jsonb,$4)`, id, bookingID, string(source), documentRef); err != nil {
		return err
	}
	return tx.Commit()
}

// ReviewBookingNoShow appends an independently audited revision. A stale
// operator view cannot overwrite a concurrent decision.
func (c *Checker) ReviewBookingNoShow(ctx context.Context, actor, bookingID, responsibility, documentRef, reason, code, expectedState, expectedHash string, expectedRevision int64, key [32]byte, now time.Time) error {
	documentRef, reason = strings.TrimSpace(documentRef), strings.TrimSpace(reason)
	switch responsibility {
	case "CLIENT", "SPECIALIST", "BOTH", "PLATFORM", "UNKNOWN":
	default:
		return specialist.ErrOfferNotAuthorized
	}
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(bookingID) ||
		len(documentRef) < 10 || len(documentRef) > 500 || len(reason) < 10 || len(reason) > 500 || expectedRevision < 0 || key == ([32]byte{}) {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "booking-no-show/"+bookingID); err != nil {
		return err
	}
	var state string
	err = tx.QueryRowContext(ctx, `SELECT b.state FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
		WHERE b.id=$1::uuid AND b.state IN ('CONFIRMED','NO_SHOW') AND b.ends_at<=now() AND b.client_identity_id<>$2::uuid
		AND s.specialist_identity_id<>$2::uuid AND s.tenant_scope='specialist/live' FOR UPDATE OF b`, bookingID, actor).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	var source []byte
	var hash string
	var revision int64
	var technical bool
	err = tx.QueryRowContext(ctx, `SELECT s.source_set,encode(sha256(convert_to(s.source_set::text,'UTF8')),'hex'),s.technical_failure,coalesce((SELECT max(r.revision)
		FROM booking_no_show_reviews r WHERE r.booking_id=s.booking_id),0)
		FROM booking_no_show_candidates s WHERE s.booking_id=$1::uuid`, bookingID).Scan(&source, &hash, &technical, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if state != expectedState || hash != expectedHash || revision != expectedRevision || (technical && responsibility != "PLATFORM" && responsibility != "UNKNOWN") {
		return specialist.ErrSlotConflict
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	// Failed factor checks commit only the failure counter. Mutate the booking
	// strictly after successful proof, in the same transaction as the review.
	if state == "CONFIRMED" {
		if responsibility == "UNKNOWN" || responsibility == "PLATFORM" {
			return specialist.ErrSlotConflict
		}
		if _, err = tx.ExecContext(ctx, `UPDATE bookings SET state='NO_SHOW',updated_at=now()
			WHERE id=$1::uuid AND state='CONFIRMED'`, bookingID); err != nil {
			return err
		}
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.booking.no-show.review','apgic/platform-admin',$3,
		jsonb_build_object('responsibility',$4::text,'document_ref',$5::text,'revision',$6::bigint),
		$7,'booking-no-show-v1',$8)`, id, actor, "booking-no-show/"+bookingID, responsibility, documentRef, revision+1, reason, "no-show:"+id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_no_show_reviews(id,booking_id,revision,responsibility,source_set,document_ref)
		VALUES($1::uuid,$2::uuid,$3,$4,$5::jsonb,$6)`, id, bookingID, revision+1, responsibility, string(source), documentRef); err != nil {
		return err
	}
	return tx.Commit()
}
