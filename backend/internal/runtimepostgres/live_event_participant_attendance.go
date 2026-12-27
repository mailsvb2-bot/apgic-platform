package runtimepostgres

// participantAttendance projects immutable evidence through the exact
// registration owner. Transport JOINED is not media participation. A missing
// snapshot is not proof of absence; neither status grants current admission.
// The argument is an internal SQL alias, never request input.
func participantAttendance(reg string) string {
	return `CASE WHEN ` + reg + `.id IS NULL THEN ''
 WHEN EXISTS(SELECT 1 FROM live_event_attendance_snapshots a WHERE a.event_id=` + reg + `.event_id AND a.identity_id=` + reg + `.identity_id) THEN 'MEDIA_CONFIRMED'
 WHEN EXISTS(SELECT 1 FROM live_event_attendance_facts a WHERE a.event_id=` + reg + `.event_id AND a.registration_id=` + reg + `.id AND a.fact_type='JOINED') THEN 'TRANSPORT_ONLY'
 ELSE 'UNVERIFIED' END`
}
