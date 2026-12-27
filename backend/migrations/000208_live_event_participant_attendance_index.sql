-- Read immutable historical transport evidence by its exact registration owner.
-- This additive partial index neither changes admission nor rewrites any facts.
CREATE INDEX live_event_attendance_joined_registration
 ON live_event_attendance_facts(registration_id, event_id)
 WHERE fact_type='JOINED';
