-- Reschedule evidence must describe a committed booking revision, not an
-- orphaned permission to modify a booking later.
CREATE FUNCTION apgic_reschedule_committed_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS (
   SELECT 1 FROM bookings b
   WHERE b.id=NEW.booking_id AND b.slot_id=NEW.new_slot_id
     AND b.hold_id=NEW.new_hold_id AND b.starts_at=NEW.new_starts_at
     AND b.ends_at=NEW.new_ends_at AND b.updated_at>=NEW.applied_at
 ) AND NOT EXISTS (
   SELECT 1 FROM booking_reschedules later
   WHERE later.booking_id=NEW.booking_id AND later.applied_at>NEW.applied_at
     AND later.old_slot_id=NEW.new_slot_id AND later.old_hold_id=NEW.new_hold_id
     AND later.old_starts_at=NEW.new_starts_at AND later.old_ends_at=NEW.new_ends_at
 ) THEN
   RAISE EXCEPTION 'reschedule evidence requires committed canonical booking revision';
 END IF;
 RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER booking_reschedules_committed_guard
AFTER INSERT ON booking_reschedules DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION apgic_reschedule_committed_guard();

-- Keep the provider lifecycle window tied to the latest revision. A late
-- event from the previous consultation time cannot start the moved session.
CREATE FUNCTION apgic_rescheduled_consultation_fact_window()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE revision booking_reschedules%ROWTYPE;
BEGIN
 SELECT r.* INTO revision FROM booking_reschedules r
 JOIN consultation_sessions s ON s.booking_id=r.booking_id
 WHERE s.id=NEW.session_id ORDER BY r.applied_at DESC LIMIT 1;
 IF FOUND AND (NEW.occurred_at<revision.applied_at OR
     NEW.occurred_at<revision.new_starts_at-interval '15 minutes') THEN
   RAISE EXCEPTION 'provider fact predates current consultation schedule';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER b_rescheduled_consultation_fact_window
BEFORE INSERT ON consultation_lifecycle_facts
FOR EACH ROW EXECUTE FUNCTION apgic_rescheduled_consultation_fact_window();
