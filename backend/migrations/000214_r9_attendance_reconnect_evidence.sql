-- UCR counts the initial Join separately from each authenticated reconnect.
-- A reconnect can yield another MediaReady transport observation. Preserve
-- the provider's exact counts rather than inventing additional Join events.
-- Existing append-only snapshots/writers retain reconnect_count=0.
ALTER TABLE live_event_attendance_snapshots
    ADD COLUMN reconnect_count integer NOT NULL DEFAULT 0
        CHECK (reconnect_count >= 0);
ALTER TABLE live_event_attendance_snapshots
    DROP CONSTRAINT r9_media_ready_count_check,
    ADD CONSTRAINT r9_media_ready_count_check CHECK (
        media_ready_count > 0
        AND media_ready_count::bigint <= join_count::bigint + reconnect_count::bigint
    );
