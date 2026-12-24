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
	 WHERE e.identity_id=$1::uuid`
const academyMyCertificatesSQL = academyCertificateProjectionSQL + `
 ORDER BY cert.issued_at DESC,cert.id DESC LIMIT 100`

// AcademyMyCertificates reads only immutable credentials issued to the signed
// learner. Refunds revoke lesson access, not historical certificate visibility.
// Revoked certificates remain visible with their actual canonical state.
func (c *Checker) AcademyMyCertificates(actor string) ([]academy.LearnerCertificate, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	if actor == "" {
		return nil, academy.ErrDenied
	}
	ctx, cancel := academyContext()
	defer cancel()
	rows, err := c.db.QueryContext(ctx, academyMyCertificatesSQL, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	certificates := []academy.LearnerCertificate{}
	for rows.Next() {
		cert, err := scanLearnerCertificate(rows)
		if err != nil {
			return nil, err
		}
		certificates = append(certificates, cert)
	}
	return certificates, rows.Err()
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
