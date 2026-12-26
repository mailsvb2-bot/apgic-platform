-- Existing registration owner projection; no new registration/payment table.
CREATE INDEX live_event_free_registration_owner_cursor_idx
 ON live_event_registrations(identity_id,id) WHERE payment_order_id IS NULL;
