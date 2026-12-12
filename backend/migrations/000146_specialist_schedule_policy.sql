-- Working-time policy is optional; existing specialists retain their schedule.
-- A single predicate governs read projections and fresh holds. Existing
-- bookings and previously acquired holds are not cancelled by policy changes.
CREATE TABLE specialist_schedule_policies (
 specialist_identity_id uuid PRIMARY KEY REFERENCES identities(id),
 timezone text NOT NULL,
 working_days integer NOT NULL CHECK (working_days BETWEEN 1 AND 127),
 start_minute integer NOT NULL CHECK (start_minute BETWEEN 0 AND 1439),
 end_minute integer NOT NULL CHECK (end_minute BETWEEN 1 AND 1440),
 break_start integer NOT NULL CHECK (break_start BETWEEN 0 AND 1440),
 break_end integer NOT NULL CHECK (break_end BETWEEN 0 AND 1440),
 max_meetings integer NOT NULL CHECK (max_meetings BETWEEN 1 AND 100),
 CHECK (start_minute < end_minute),
 CHECK ((break_start=0 AND break_end=0) OR (start_minute<=break_start AND break_start<break_end AND break_end<=end_minute))
);

CREATE FUNCTION apgic_schedule_policy_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_timezone_names WHERE name=NEW.timezone) THEN
  RAISE EXCEPTION 'invalid specialist schedule timezone';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||NEW.specialist_identity_id::text,0));
 RETURN NEW;
END $$;
CREATE TRIGGER specialist_schedule_policy_guard BEFORE INSERT OR UPDATE ON specialist_schedule_policies
FOR EACH ROW EXECUTE FUNCTION apgic_schedule_policy_guard();

CREATE FUNCTION apgic_schedule_allows(p_owner uuid,p_start timestamptz,p_end timestamptz,p_slot uuid)
RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
DECLARE
 p specialist_schedule_policies%ROWTYPE;
 local_start timestamp;
 local_end timestamp;
 first_min numeric;
 last_min numeric;
 occupied integer;
BEGIN
 SELECT * INTO p FROM specialist_schedule_policies WHERE specialist_identity_id=p_owner;
 IF NOT FOUND THEN RETURN true; END IF;
 local_start:=p_start AT TIME ZONE p.timezone;
 local_end:=p_end AT TIME ZONE p.timezone;
 first_min:=extract(epoch FROM local_start-local_start::date::timestamp)/60;
 last_min:=extract(epoch FROM local_end-local_start::date::timestamp)/60;
 IF (p.working_days & (1 << (extract(isodow FROM local_start)::integer-1)))=0
  OR first_min<p.start_minute OR last_min>p.end_minute OR last_min<=first_min
  OR (p.break_end>p.break_start AND first_min<p.break_end AND last_min>p.break_start) THEN
  RETURN false;
 END IF;
 SELECT count(*) INTO occupied FROM booking_slots s
 WHERE s.specialist_identity_id=p_owner AND s.tenant_scope='specialist/live'
 AND s.id IS DISTINCT FROM p_slot
 AND s.starts_at >= (local_start::date::timestamp AT TIME ZONE p.timezone)
 AND s.starts_at < ((local_start::date+1)::timestamp AT TIME ZONE p.timezone)
 AND (EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id=s.id AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED','COMPLETED','NO_SHOW'))
 OR EXISTS (SELECT 1 FROM booking_holds h WHERE h.slot_id=s.id AND h.state='ACTIVE' AND h.expires_at>clock_timestamp()));
 RETURN occupied<p.max_meetings;
END $$;

CREATE FUNCTION apgic_schedule_hold_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE s booking_slots%ROWTYPE;
BEGIN
 SELECT * INTO s FROM booking_slots WHERE id=NEW.slot_id;
 IF s.tenant_scope='specialist/live' THEN
  PERFORM pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||s.specialist_identity_id::text,0));
  IF NOT apgic_schedule_allows(s.specialist_identity_id,s.starts_at,s.ends_at,s.id) THEN
   RAISE EXCEPTION 'live booking offer no longer eligible';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_holds_schedule_guard BEFORE INSERT ON booking_holds
FOR EACH ROW EXECUTE FUNCTION apgic_schedule_hold_guard();
