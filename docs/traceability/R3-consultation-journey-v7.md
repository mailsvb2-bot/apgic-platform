# R3: participant readiness → verified provider lifecycle → persisted client outcome

## Owner boundary

- APGIC persists the participant **ready check** separately from provider **JOINED / STARTED / ENDED** facts.
- Only signed CommunicationProvider events may mutate the authoritative consultation lifecycle; a browser cannot fake attendance or completion.
- A client can append a bounded self-reported progress + matching-satisfaction observation **only after** provider-evidenced COMPLETED. Self-report is not a clinical outcome claim.
- The client outcome table is append-only, scoped to booking owner and never joined into growth exports. Raw audio, transcript and sensitive free text are not stored.
- Neither readiness nor outcome create payment attempts, refunds, or changes to ledger.

## Interfaces

- GET/POST `/v1/consultations/{bookingID}/ready`: authenticated client or booked specialist; POST within [start - 15m, end] for confirmed booking only; idempotent and durable.
- GET/POST `/v1/consultations/{bookingID}/outcome`: authenticated client only; POST requires previously completed canonical session; 16–128 char key; immutable result record; idempotent replay with same payload, conflict on drift.
- GET `/v1/consultations/{bookingID}/result`: signed-session read of durable provider projection for either actual booked participant (client or specialist). Missing/inaccessible returns identical 404.

## Release evidence / intentionally not claimed

Mapped to APGIC-CONSULT-001/002, APGIC-PRIV-001, APGIC-DATA-001, APGIC-COMM-001, APGIC-MOBILE-009. These changes do not establish live third-party room provisioning, media connectivity, provider credential issuance or actual mobile device verification. Existing verified provider webhook pipeline and separate conformance tests remain the sole owner of JOINED/ENDED evidence. Do not mark any requirement VERIFIED until staging media call and multi-surface proof exist.

Required next certification: configured provider capabilities and credentials, booked specialist+client ready and scoped join, real 1:1 media, signed STARTED/ENDED, verified read after process restart, forced disconnect/reconnect, technical failure refund/reschedule routing and native lifecycle proof.

## Database negative-proof matrix

`backend/migrations/ci_r3_consultation_outcome_invariants.sql` proves both-side readiness, repeat idempotency, lack of fabricated provider presence, foreign principal denial, append-only records, no unverified outcomes, no specialist impersonation, bounded ratings, and no raw consultation columns. The readiness and outcome tables are now launch readiness dependencies. This remains simulated CI evidence rather than a live media provider certification.

## R3 media owner + durable failure history

The primary booking state and provider-confirmed session state are updated transactionally on signed `ENDED`: `bookings.state=COMPLETED` iff the authoritative `consultation_sessions.state=COMPLETED`. Signed lifecycle facts, evidence references and recovery decisions remain append-only. A separate owner-authorized `GET /v1/consultations/{bookingID}/timeline` rehydrates the complete metadata-only history through a repeatable-read PostgreSQL snapshot; inaccessible bookings are indistinguishable from absent sessions. Cancelled and no-show bookings can still display an existing consultation history; the browser does not infer media completion.

The latest communication join preparation additionally requires **both** saved participant readiness acknowledgements; these never count as JOINED/STARTED. A terminal completed or technically failed session cannot issue new room grants even if its booking remains economically confirmed. The terminal guard at PostgreSQL insert enforces this beyond the HTTP endpoint.

The specialist's separate `/specialist/consultations/{id}` page reuses the canonical participant-authenticated readiness, join, result and timeline. No separate specialist lifecycle brain is introduced.

**Open real-world acceptance gap:** signing/writing tests plus simulated LiveKit events do not establish a two-human production call. A live SFU test with audio/video both ways, restart of API process and connector outbox, network drop/recovery, entitlement revocation, signed completion, cancellation/reschedule/refund by canonical owners and mobile interruption remain mandatory. No production launch or 100% coverage should be claimed until such evidence is stored.

## Direct consultation handoff and current authority

The native personal cabinet opens a server-owned confirmed booking directly, without copying a UUID. The existing native consultation surface still handles readiness, provider handoff and signed completion. Web and native validate the same readiness/grant shape; stale view responses and expired grants cannot open a room. Web keeps the credential out of the DOM and replays its exact idempotency key at handoff; revoked access never navigates to the media provider. A specialist cannot submit the client's private outcome.

The PostgreSQL join query now binds the actual participant in the query, making missing and foreign bookings indistinguishable and distinguishing valid participants from an unavailable provider. The API reauthenticates and re-reads the canonical entitlement after an external issuer returns, before recording a grant using the completion time. The isolated CI test uses the real signed HTTP handler, PostgreSQL join owner, an idempotent synthetic issuer, a revoked entitlement and a persisted authorization count (one valid, zero revoked). This is not a real media call or provider certification.

### Live specialist booking and earlier appointment recovery

The native personal workspace now carries the same authenticated session
to the waitlist and existing checkout owner. An earlier appointment transfer
reads the original confirmed booking and captured order, submits the existing
waitlist reschedule command once, and reads both canonical projections again.
It opens the newly scheduled booking in the native consultation view only
when the server confirms the same booking and unchanged order. Changing
identity/session or receiving uncertain evidence invalidates the response.
The hold, consultation, order and notification owners are unchanged.

The actual live slot owns a priced specialist offer; it does not duplicate the
product ID. Migration 000162 aligns the existing order guard with that offer
and hold provenance, immutable price, currency and published product, while
preserving the legacy booking and direct Academy rules. The capture-to-
consultation entitlement insert also binds only its actual SQL parameters.
No historical booking, order or price is rewritten by the migration.

The PostgreSQL integration test provisions a reviewed specialist, real
published consultation offer, two eligible time slots and signed client
sessions. A synthetic bank transport, never a real payment, confirms the
existing API's capture boundary. It then tests earlier-time selection,
foreign-client and later-slot rejection, exact transfer replay, unchanged
booking/order, one capture, both entitlement revisions, and one notification
per participant. This is a platform appointment lifecycle, not bank
execution or a claim that a real provider or production deployment is ready.

### Private post-consultation outcome: native and web

A completed visit in the native client's signed personal history opens the
same consultation owner as an upcoming booking, but in historical read/feedback
mode. The completed web detail also permits a verified client report even when
an external payment status is temporarily unavailable; no new room grant can
be issued in historical mode. Both surfaces use the shared generated outcome
contract and fail closed on malformed, foreign, unfinished, or role-changed
records. The client explicitly selects both ratings and submits only after a
fresh participant and provider-completion read. Failed/unknown responses retain
the exact request. An identical selection anchored to the last observed report
has a deterministic idempotency key, while a deliberate new report after the
prior server receipt has a different anchor. No feedback is stored on the device
or sent to telemetry. Existing personal check-ins remain a separate longitudinal
observation, not a medical outcome claim. The HTTP owner rejects omitted/null
ratings and trailing JSON before recording. This does not certify third-party
media or production payment operations.
### Participant-agreed rescheduling in both directions

A confirmed paid consultation can receive a new exact minute-precision
proposal from either participant. A proposal does not reserve a slot, change
the appointment, trigger payment, or consent on behalf of the other participant.
Only the other participant can accept or decline; the proposer can withdraw.
The existing 15-minute before-start safeguard remains. The client and
specialist Web and native panels use the same signed booking-scoped endpoint,
display incoming proposals, and reload authoritative appointment data on
acceptance.

Acceptance delegates to the existing PostgreSQL booking revision and hold
owner. It preserves booking/order/amount and duration; a new time can overlap
the old appointment itself. The specialist's agreed time may retire intersecting
unreserved availability, never another active reservation. Historical slot
records are retained; changing their availability requires the accepted revision
in the same transaction. The canonical offer, working-time policy, client
overlap, captured-payment, consultation/media, entitlement and calendar guards
remain authoritative. Accepted revisions continue to enqueue the existing
participant notices and calendar projection.

The isolated paid-booking integration extends the earlier-waitlist case with
alternating participant initiators, exact later/earlier minute shifts (including
overlap), day/hour shifts, a return to a retired time, idempotent accept, foreign
session denial, a conflicting actual hold, rejection/withdrawal and unchanged
order/capture. External payment remains synthetic. Native protocol tests and
browser scenarios exercise proposal creation/approval through the user
interfaces. Physical client, live notification dispatch and production
acceptance remain separate.

### Specific specialist waitlist: current authority and recoverable reservation

A signed specific-specialist preference is accepted only for an existing
confirmed intent and currently published, compatible profile. The public
directory owner supplies the specialist display name even when there are no
priced/free slots; an unpublished or incompatible profile is not exposed as
available. Preferences are still not reservations. The owner-specific
projection distinguishes waiting, available, unavailable, expired, reserved
and transferred states. A publication change never erases an already
durable hold or confirmed booking. No specialist-side access to a client's
private preference is introduced: the existing calendar owner exposes an
accepted exclusive hold only as reserved time, not an invented booking.

Web and native submit the same 7/14/30-day preference contract and verify
the actual acknowledged date and selected specialist. A slot acceptance
uses the existing waitlist/booking owner, not a second reservation path.
Both clients validate the returned slot and independently re-read the
specific waitlist entry, hold and booking identity before entering the
existing checkout. A lost or contradictory response cannot start checkout
or cause an automatic repeat mutation; the signed read recovers an already
committed hold. Removing a preference explicitly leaves the booking intact.
Notification and payment owners, consent and provider boundaries remain
unchanged.

The signed HTTP/isolated PostgreSQL live-supply test covers unrelated and
unpublished specialist rejection, named waiting without availability,
withdrawal, expiry, republishing, reservation/readback after restart,
foreign-client denial, specialist calendar exclusivity, notification
episode replay and recovery after publication revocation. Desktop Web
protocol fixtures and native shared-contract tests cover rejected receipts,
mismatched canonical readback, account-context invalidation and uncertain
responses. Previous paid appointment transfer acceptance remains mandatory.
No real payment or notification dispatch, native physical device, or
production readiness is inferred.

Real browser integration also exposed a preexisting personal-cabinet blocker:
PostgreSQL's database/sql driver returns HelpIntent topic arrays as strings,
not Go slices. The previous projection returned HTTP 503 for any owner with a
request (including a newly joined waitlist). The canonical personal reader now
uses the same explicit JSON array projection as the journey owner; the isolated
integration proves both a confirmed multi-topic request and an empty draft,
with private text omitted and foreign sessions isolated across restart.
