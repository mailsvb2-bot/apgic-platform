-- Preferred intervals affect presentation, never eligibility or paid rights.
ALTER TABLE specialist_schedule_policies
 ADD COLUMN priority_start integer NOT NULL DEFAULT 0,
 ADD COLUMN priority_end integer NOT NULL DEFAULT 0,
 ADD CHECK ((priority_start=0 AND priority_end=0) OR (start_minute<=priority_start AND priority_start<priority_end AND priority_end<=end_minute));

CREATE FUNCTION apgic_schedule_priority(p_owner uuid,p_start timestamptz,p_end timestamptz)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
 SELECT 1 FROM specialist_schedule_policies p
 WHERE p.specialist_identity_id=p_owner AND p.priority_end>p.priority_start
 AND extract(epoch FROM (p_start AT TIME ZONE p.timezone)-(p_start AT TIME ZONE p.timezone)::date::timestamp)/60>=p.priority_start
 AND extract(epoch FROM (p_end AT TIME ZONE p.timezone)-(p_start AT TIME ZONE p.timezone)::date::timestamp)/60<=p.priority_end
 AND (p_end AT TIME ZONE p.timezone)>(p_start AT TIME ZONE p.timezone)
 )
$$;
