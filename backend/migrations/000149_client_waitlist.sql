-- Waitlist is a revocable client preference, never a reservation or payment.
CREATE TABLE client_waitlist (
 id uuid PRIMARY KEY,
 identity_id uuid NOT NULL REFERENCES identities(id),
 intent_id uuid NOT NULL REFERENCES help_intents(id) ON DELETE CASCADE,
 mode text NOT NULL CHECK(mode IN ('SPECIFIC','EARLIER')),
 specialist_id uuid REFERENCES specialist_profiles(id) ON DELETE CASCADE,
 booking_id uuid REFERENCES bookings(id),
 before_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((mode='SPECIFIC' AND specialist_id IS NOT NULL AND booking_id IS NULL)
 OR (mode='EARLIER' AND specialist_id IS NULL AND booking_id IS NOT NULL))
);
CREATE INDEX client_waitlist_owner_idx ON client_waitlist(identity_id,created_at);
CREATE UNIQUE INDEX client_waitlist_specific_unique ON client_waitlist(identity_id,intent_id,specialist_id) WHERE mode='SPECIFIC';
CREATE UNIQUE INDEX client_waitlist_earlier_unique ON client_waitlist(identity_id,booking_id) WHERE mode='EARLIER';
