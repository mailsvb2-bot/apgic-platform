# R2 — current private booking calendar export (APGIC-CAL-001)

The canonical booking remains the owner of the appointment. The client
and the specialist can export a confirmed appointment into a calendar
even without an external calendar connector. This is a private snapshot,
not a subscription or external calendar synchronization.

- The existing signed participant authority checks the same booking and
  specialist association as the appointment/reschedule projection.
- One database statement reads the current booking and count of applied
  moves; pending proposals and stale historical receipts do not set its
  date or revision.
- The API returns a private, no-store RFC 5545 file with UTC timestamps,
  a stable opaque UID, and a sequence derived from applied moves. It
  excludes names, diagnosis/topic, order/payment, provider room URL and
  raw identity or booking identifiers. Unauthenticated/foreign access
  and nonexportable bookings fail closed.
- The web client and specialist appointment controls lead to one shared
  download page, which requests the current file at the moment of export.
  The shared existing private snapshot validator covers both booking and live-event formats. The signed account is confirmed before and after the read; the booking request carries its exact expected identity, checked by the existing participant endpoint. A stale account or noncanonical file is not downloaded.
  Native controls explicitly open this same signed web route; web login
  may be required. They do not transfer the native cookie or claim that
  a device calendar import automatically occurred.
- An updated file must be imported after a confirmed move; a canceled
  appointment must be removed from the external calendar manually.
  No external calendar provider is called and there is no payment effect.

## Evidence and limits

The pure calendar test verifies exact UTC/CRLF format, private fields,
stable UID, revision progression, and refused invalid/non-confirmed
snapshots. The signed PostgreSQL integration test verifies the export
before and after the canonical paid waitlist transfer, bilateral
minute/hour/day proposals, replays and concurrent acceptance; the
unchanged order and one synthetic capture are checked by the existing
journey. Anonymous and foreign requests do not receive a file, and an
unpaid booking is not exportable.

The Playwright tests verify fresh download, denied state, updated bytes
and the actual client/specialist navigation with isolated API fixtures
on phone/tablet/desktop. The native contract test validates the canonical
browser-handoff path and rejects malformed/credential-bearing identifiers.

Additional local acceptance used the actual built Next web application
behind loopback TLS, actual signed Go API, and isolated PostgreSQL 16.2
with all 183 migrations. Twelve cases passed: three viewport sizes,
client and specialist download bytes identical to the last canonical
revision, anonymous 401 and foreign 404 with no download. The launcher
was temporary test infrastructure, not an application bypass. No
external calendar, payment or production call occurred.

The signed specialist workspace journey now exercises the current canonical file, rejects noncanonical calendar responses and fences a changed signed participant during retrieval at 390/1440. The CI step requires both browser markers.

APGIC-CAL-001 remains IN_PROGRESS: real external provider event creation,
conflict/retry policy on an actual configured calendar, external client
import behavior and store/device acceptance are separate gates.

Native booking handoff uses the same bounded signed snapshot reader as live events. The selected owner and exact confirmed time are revalidated before the canonical browser page is opened; a changed account, malformed file or moved booking produces no handoff. Native does not persist the file or send credentials to the browser. The existing real PG specialist-workspace journey checks both signed participants, invalid data and switched participant before the existing Web download checks.
