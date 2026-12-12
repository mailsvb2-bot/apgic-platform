-- Attach waitlist provenance to the existing hold, not a second reservation.
ALTER TABLE booking_holds ADD COLUMN waitlist_id uuid REFERENCES client_waitlist(id) ON DELETE SET NULL;
CREATE INDEX booking_holds_waitlist_idx ON booking_holds(waitlist_id) WHERE waitlist_id IS NOT NULL;

CREATE FUNCTION apgic_waitlist_hold_allowed(p_wait uuid,p_owner uuid,p_intent uuid,p_slot uuid)
RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
DECLARE w client_waitlist%ROWTYPE;
BEGIN
 SELECT * INTO w FROM client_waitlist WHERE id=p_wait AND identity_id=p_owner AND intent_id=p_intent FOR UPDATE;
 IF NOT FOUND THEN RETURN false; END IF;
 IF EXISTS (SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id
 WHERE h.waitlist_id=w.id AND ((h.state='ACTIVE' AND h.expires_at>clock_timestamp()) OR b.state IN ('PENDING_PAYMENT','CONFIRMED'))) THEN
  RETURN false;
 END IF;
 RETURN EXISTS (
 SELECT 1 FROM booking_slots s JOIN specialist_bookable_offers o ON o.id=s.specialist_offer_id
 JOIN help_intents i ON i.id=w.intent_id AND i.identity_id=p_owner AND i.state='CONFIRMED'
 WHERE s.id=p_slot AND s.tenant_scope='specialist/live' AND o.topic_id=ANY(i.topics)
 AND s.starts_at>clock_timestamp()+interval '15 minutes'
 AND ((w.mode='SPECIFIC' AND o.specialist_id=w.specialist_id AND s.ends_at<=w.before_at)
 OR (w.mode='EARLIER' AND EXISTS (SELECT 1 FROM bookings b JOIN booking_holds h ON h.id=b.hold_id
 WHERE b.id=w.booking_id AND b.client_identity_id=p_owner AND b.state='CONFIRMED' AND h.help_intent_id=p_intent AND s.ends_at<=b.starts_at)))
 );
END $$;
