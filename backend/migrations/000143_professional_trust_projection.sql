-- Rebuildable professional trust evidence, not a second qualification owner.
CREATE VIEW specialist_current_verified_ratings AS
 SELECT specialist_id,count(*) AS review_count,sum(rating) AS rating_total,
 avg(rating)::float8 AS rating_average
 FROM specialist_verified_feedback
 WHERE state='APPROVED' AND submitted_at>=now()-interval '365 days'
 AND submitted_at<=now() AND reviewed_at<=now()
 GROUP BY specialist_id;

CREATE VIEW specialist_topic_learning_evidence AS
 SELECT sp.id AS specialist_id,m.topic_id,count(DISTINCT e.version_id) AS completed_versions
 FROM specialist_profiles sp
 JOIN academy_enrollments e ON e.identity_id=sp.identity_id AND e.state='COMPLETED'
 JOIN academy_certificates cert ON cert.enrollment_id=e.id AND cert.state='ACTIVE'
 JOIN academy_evidence_candidates candidate ON candidate.certificate_id=cert.id
 AND candidate.candidate_identity_id=sp.identity_id
 JOIN academy_market_competencies m ON m.version_id=e.version_id
 AND m.revoked_at IS NULL AND m.approved_at<=now()
 JOIN academy_course_versions v ON v.id=e.version_id AND v.state='PUBLISHED'
 JOIN academy_courses c ON c.id=v.course_id AND c.author_id<>sp.identity_id
 WHERE cert.issued_at<=now()
 GROUP BY sp.id,m.topic_id;

CREATE VIEW specialist_topic_trust AS
 SELECT cap.specialist_id,cap.topic_id,
 count(DISTINCT evidence.id) AS accepted_documents,
 COALESCE(learning.completed_versions,0) AS completed_versions
 FROM specialist_capabilities cap
 JOIN specialist_profiles sp ON sp.id=cap.specialist_id
 LEFT JOIN specialist_evidence evidence ON evidence.specialist_id=cap.specialist_id
 AND evidence.topic_id=cap.topic_id AND evidence.state='ACCEPTED'
 AND evidence.evidence_ref=ANY(cap.evidence_refs)
 AND evidence.reviewed_at<=now() AND evidence.reviewer_ref<>sp.identity_id::text
 LEFT JOIN specialist_topic_learning_evidence learning ON learning.specialist_id=cap.specialist_id
 AND learning.topic_id=cap.topic_id
 WHERE cap.evidence_state='APGIC_VERIFIED' AND cap.verification_state='ACTIVE'
 AND cap.verified_at<=now() AND (cap.expires_at IS NULL OR cap.expires_at>now())
 GROUP BY cap.specialist_id,cap.topic_id,learning.completed_versions;
REVOKE ALL ON specialist_current_verified_ratings,specialist_topic_learning_evidence,specialist_topic_trust FROM PUBLIC;
