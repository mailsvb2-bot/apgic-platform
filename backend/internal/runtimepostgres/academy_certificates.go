package runtimepostgres

import (
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// academyMyCertificatesSQL must agree with the actual lesson-access gate:
// terminal enrollments cannot be reported as having active lesson access even
// when their historical captured entitlement remains active.
const academyCertificateProjectionSQL = `SELECT cert.id::text, e.id::text, e.version_id::text,
	 COALESCE(v.title_snapshot,c.title), v.version_no, cert.state,
	 cert.verification_token, candidate.state, cert.issued_at,
	 CASE WHEN e.state IN ('ACTIVE','COMPLETED') AND academy_entitlement_is_active(e.entitlement_id)
	   THEN 'ACTIVE' ELSE 'REVOKED' END
	 FROM academy_certificates cert
	 JOIN academy_enrollments e ON e.id=cert.enrollment_id
	 JOIN academy_course_versions v ON v.id=e.version_id
	 JOIN academy_courses c ON c.id=v.course_id
	 JOIN academy_evidence_candidates candidate ON candidate.certificate_id=cert.id
	   AND candidate.candidate_identity_id=e.identity_id
	 WHERE e.identity_id=$1::uuid
 AND NOT apgic_account_restricted(e.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')`

// AcademyMyCertificates retains the bounded legacy read. The page owner uses the
// same projection and carries the current signed account for every continuation.
func (c *Checker) AcademyMyCertificates(actor string) ([]academy.LearnerCertificate, error) {
	page, err := c.AcademyMyCertificatePage(actor, "", 100)
	return page.Certificates, err
}

func (c *Checker) AcademyMyCertificatePage(actor, after string, limit int) (academy.LearnerCertificatePage, error) {
	page := academy.LearnerCertificatePage{IdentityID: actor, Certificates: []academy.LearnerCertificate{}}
	if c == nil || c.db == nil {
		return page, academy.ErrUnavailable
	}
	if actor == "" {
		return page, academy.ErrDenied
	}
	if !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || limit < 1 || limit > 100 {
		return page, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	// One read-only snapshot binds both the authorization check and cursor
	// receipt to the rows. Revocation of the lesson entitlement is not a
	// restriction on reading one's historically issued credential.
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid
 AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return page, err
	}
	if !allowed {
		return page, academy.ErrDenied
	}
	query, args := academyCertificateProjectionSQL, []any{actor}
	if after != "" {
		cursor, err := scanLearnerCertificate(tx.QueryRowContext(ctx, academyCertificateProjectionSQL+" AND cert.id=$2::uuid", actor, after))
		if errors.Is(err, sql.ErrNoRows) {
			return page, academy.ErrNotFound
		}
		if err != nil {
			return page, err
		}
		query += " AND (cert.issued_at,cert.id)<($2,$3::uuid) ORDER BY cert.issued_at DESC,cert.id DESC LIMIT $4"
		args = append(args, cursor.IssuedAt, cursor.ID, limit+1)
	} else {
		query += " ORDER BY cert.issued_at DESC,cert.id DESC LIMIT $2"
		args = append(args, limit+1)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		cert, err := scanLearnerCertificate(rows)
		if err != nil {
			return page, err
		}
		page.Certificates = append(page.Certificates, cert)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	if len(page.Certificates) > limit {
		page.Certificates = page.Certificates[:limit]
		page.NextCursor = page.Certificates[limit-1].ID
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}

// AcademyEnrollmentCertificate reads the exact durable completion credential,
// independently of the bounded history list. Revoked access does not erase
// historical evidence, and foreign/missing enrollment ids are indistinguishable.
func (c *Checker) AcademyEnrollmentCertificate(actor, enrollmentID string) (academy.LearnerCertificate, error) {
	if c == nil || c.db == nil {
		return academy.LearnerCertificate{}, academy.ErrUnavailable
	}
	if actor == "" {
		return academy.LearnerCertificate{}, academy.ErrDenied
	}
	ctx, cancel := academyContext()
	defer cancel()
	cert, err := scanLearnerCertificate(c.db.QueryRowContext(ctx,
		academyCertificateProjectionSQL+" AND e.id=$2::uuid", actor, enrollmentID))
	if errors.Is(err, sql.ErrNoRows) {
		return academy.LearnerCertificate{}, academy.ErrNotFound
	}
	return cert, err
}

func scanLearnerCertificate(row interface{ Scan(...any) error }) (academy.LearnerCertificate, error) {
	var cert academy.LearnerCertificate
	var token string
	if err := row.Scan(&cert.ID, &cert.EnrollmentID, &cert.VersionID, &cert.CourseTitle,
		&cert.CourseVersion, &cert.State, &token, &cert.EvidenceCandidateState,
		&cert.IssuedAt, &cert.LearningAccessState); err != nil {
		return academy.LearnerCertificate{}, err
	}
	// The opaque, public-verification token is returned in a same-origin URL;
	// it never grants lesson access or exposes the learner's identity.
	cert.VerificationURL = "/v1/academy/certificates/verify/" + token
	return cert, nil
}
