-- Historical references must not own the live specialist profile or capability.
-- These keys carry no name, biography, identity mapping or document references.
CREATE TABLE specialist_history_subjects (id uuid PRIMARY KEY);
INSERT INTO specialist_history_subjects SELECT id FROM specialist_profiles;
CREATE TABLE specialist_history_topics (
  specialist_id uuid NOT NULL REFERENCES specialist_history_subjects(id),
  topic_id text NOT NULL,
  PRIMARY KEY(specialist_id,topic_id)
);
INSERT INTO specialist_history_topics SELECT specialist_id,topic_id FROM specialist_capabilities;

CREATE FUNCTION apgic_register_specialist_history_subject()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO specialist_history_subjects(id) VALUES(NEW.id);
  RETURN NEW;
END;
$$;
CREATE TRIGGER specialist_history_subject_register BEFORE INSERT ON specialist_profiles
FOR EACH ROW EXECUTE FUNCTION apgic_register_specialist_history_subject();
CREATE FUNCTION apgic_register_specialist_history_topic()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO specialist_history_topics(specialist_id,topic_id)
  VALUES(NEW.specialist_id,NEW.topic_id) ON CONFLICT DO NOTHING;
  RETURN NEW;
END;
$$;
CREATE TRIGGER specialist_history_topic_register BEFORE INSERT ON specialist_capabilities
FOR EACH ROW EXECUTE FUNCTION apgic_register_specialist_history_topic();

ALTER TABLE qualification_evaluations DROP CONSTRAINT qualification_evaluations_specialist_id_topic_id_fkey,
  ADD FOREIGN KEY(specialist_id,topic_id) REFERENCES specialist_history_topics(specialist_id,topic_id);
ALTER TABLE specialist_publications DROP CONSTRAINT specialist_publications_specialist_id_topic_id_fkey,
  ADD FOREIGN KEY(specialist_id,topic_id) REFERENCES specialist_history_topics(specialist_id,topic_id);
ALTER TABLE specialist_bookable_offers DROP CONSTRAINT specialist_bookable_offers_specialist_id_fkey,
  ADD FOREIGN KEY(specialist_id) REFERENCES specialist_history_subjects(id);
ALTER TABLE specialist_verified_feedback DROP CONSTRAINT specialist_verified_feedback_specialist_id_fkey,
  ADD FOREIGN KEY(specialist_id) REFERENCES specialist_history_subjects(id);

-- Only an existing live capability can authorize a NEW qualification decision.
CREATE FUNCTION apgic_qualification_live_subject_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM 1 FROM specialist_capabilities WHERE specialist_id=NEW.specialist_id
    AND topic_id=NEW.topic_id FOR KEY SHARE;
  IF NOT FOUND THEN RAISE EXCEPTION 'qualification requires live capability'; END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER qualification_live_subject_guard BEFORE INSERT ON qualification_evaluations
FOR EACH ROW EXECUTE FUNCTION apgic_qualification_live_subject_guard();

-- Erase copied document references without permitting changes to the immutable
-- qualification decision or its historical subject.
CREATE FUNCTION apgic_qualification_privacy_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP='UPDATE' AND NEW.evidence_refs=ARRAY[]::text[]
    AND (to_jsonb(NEW)-'evidence_refs')=(to_jsonb(OLD)-'evidence_refs')
    AND EXISTS(SELECT 1 FROM specialist_profiles p JOIN delete_account_requests r
      ON r.identity_id=p.identity_id WHERE p.id=OLD.specialist_id
      AND r.state='IDENTITY_RECONFIRMED' AND NOT p.profile_complete
      AND p.review_state='REJECTED')
  THEN RETURN NEW; END IF;
  RAISE EXCEPTION 'qualification history is immutable except confirmed document erasure';
END;
$$;
DROP TRIGGER qualification_evaluations_append_only ON qualification_evaluations;
CREATE TRIGGER qualification_evaluations_append_only BEFORE UPDATE OR DELETE ON qualification_evaluations
FOR EACH ROW EXECUTE FUNCTION apgic_qualification_privacy_guard();

CREATE FUNCTION apgic_guard_unreferenced_specialist_erasure()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE subject uuid;
BEGIN
  IF TG_TABLE_NAME='specialist_profiles' THEN subject := OLD.id;
  ELSE subject := OLD.specialist_id; END IF;
  IF NOT EXISTS (
    SELECT 1 FROM specialist_profiles p
    JOIN delete_account_requests r ON r.identity_id=p.identity_id
    WHERE p.id=subject AND r.state='IDENTITY_RECONFIRMED'
      AND NOT p.profile_complete AND p.review_state='REJECTED'
  ) OR EXISTS (SELECT 1 FROM specialist_publications WHERE specialist_id=subject AND state='ACTIVE')
    OR EXISTS (SELECT 1 FROM specialist_bookable_offers WHERE specialist_id=subject AND state='ACTIVE')
  THEN RAISE EXCEPTION 'specialist erasure requires confirmed withdrawal'; END IF;
  RETURN OLD;
END;
$$;
DROP TRIGGER specialist_profiles_no_delete ON specialist_profiles;
CREATE TRIGGER specialist_profiles_no_delete BEFORE DELETE ON specialist_profiles
FOR EACH ROW EXECUTE FUNCTION apgic_guard_unreferenced_specialist_erasure();
DROP TRIGGER specialist_capabilities_no_delete ON specialist_capabilities;
CREATE TRIGGER specialist_capabilities_no_delete BEFORE DELETE ON specialist_capabilities
FOR EACH ROW EXECUTE FUNCTION apgic_guard_unreferenced_specialist_erasure();
DROP TRIGGER specialist_evidence_no_delete ON specialist_evidence;
CREATE TRIGGER specialist_evidence_no_delete BEFORE DELETE ON specialist_evidence
FOR EACH ROW EXECUTE FUNCTION apgic_guard_unreferenced_specialist_erasure();

CREATE FUNCTION apgic_erase_unreferenced_specialist(p_owner uuid)
RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE subject uuid;
BEGIN
  SELECT p.id INTO subject FROM specialist_profiles p
    WHERE p.identity_id=p_owner FOR UPDATE;
  IF NOT FOUND THEN RETURN true; END IF;
  UPDATE qualification_evaluations SET evidence_refs=ARRAY[]::text[]
    WHERE specialist_id=subject AND cardinality(evidence_refs)>0;
  DELETE FROM specialist_public_details WHERE specialist_id=subject;
  DELETE FROM specialist_evidence WHERE specialist_id=subject;
  DELETE FROM specialist_capabilities WHERE specialist_id=subject;
  DELETE FROM specialist_profiles WHERE id=subject;
  RETURN true;
END;
$$;
