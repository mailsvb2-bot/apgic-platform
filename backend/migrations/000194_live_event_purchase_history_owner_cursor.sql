-- Owner-scoped keyset read over existing holds. No new commercial state.
CREATE INDEX live_event_seat_holds_buyer_history
 ON live_event_seat_holds(buyer_identity_id, id);
