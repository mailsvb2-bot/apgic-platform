-- Read-only current specialist offer diagnostics, no new financial owner.
CREATE INDEX specialist_bookable_offer_owner_cursor_idx
 ON specialist_bookable_offers(specialist_identity_id,id);
