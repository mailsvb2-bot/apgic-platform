BEGIN;

-- Native provider room identity belongs to the existing append-only grant.
-- Previous reference issuers and historical grants remain nullable; no
-- historical authorization is reinterpreted or backfilled.
ALTER TABLE communication_join_authorizations
  ADD COLUMN provider_room_ref text,
  ADD CONSTRAINT communication_join_provider_room_ref_ck CHECK (
    provider_room_ref IS NULL OR (
      decision = 'ALLOW' AND credential_scope IS NOT NULL AND credential_scope = 'ROOM_JOIN'
      AND provider_room_ref ~ '^[A-Za-z0-9._-]{1,128}$'
      AND provider_credential_ref IS NOT NULL AND btrim(provider_credential_ref) <> ''
    )
  );

CREATE UNIQUE INDEX communication_join_provider_session_ref_uidx
  ON communication_join_authorizations(provider_instance_id, provider_credential_ref)
  WHERE provider_room_ref IS NOT NULL;

CREATE OR REPLACE FUNCTION apgic_communication_provider_room_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.provider_room_ref IS NOT NULL THEN
    PERFORM 1 FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
    IF EXISTS (SELECT 1 FROM communication_join_authorizations a
       WHERE a.booking_id=NEW.booking_id AND a.provider_instance_id=NEW.provider_instance_id
         AND a.provider_room_ref IS NOT NULL AND a.provider_room_ref <> NEW.provider_room_ref) THEN
      RAISE EXCEPTION 'communication provider room binding conflicts with committed authorization';
    END IF;
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER communication_join_provider_room_guard
BEFORE INSERT ON communication_join_authorizations
FOR EACH ROW EXECUTE FUNCTION apgic_communication_provider_room_guard();

COMMIT;
