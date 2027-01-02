# APGIC Personal — client history and settings (feat/client-personal)

## Canon and ownership
Canon v7 sections 4–5, 34–45, 210–211, 226–249.
APGIC-ID-001, APGIC-AUTH-001, APGIC-DATA-001, APGIC-PRIV-001,
APGIC-CONSULT-002, APGIC-MOBILE-001/003/010, APGIC-MOBILE-020.

One signed Identity owns the full client read model. Bookings, consultations,
orders and requests are read from their existing canonical PostgreSQL tables.
No duplicated consultation transcript, media or financial truth. Editable
personal display settings are isolated from legal consent and notification truth.
An empty response means there are no facts yet, not a made-up history.

## API
- GET /v1/client/personal?history_cursor=<opaque>&limit=20 (max 50)
- PUT /v1/client/personal/preferences with full display_name/locale/time_zone.
- Both require signed client session; caller identity IDs rejected/ignored.
- Cache-Control: private, no-store. History paginated by (starts_at,booking_id)
  in a read-only repeatable-read transaction.
- For complete booking/consultation details, navigate to existing canonical
  resource endpoints. The UI never marks a consultation completed locally.

## User journeys to verify in staging/production
1. Existing client session -> personal -> sees own future booking and no foreign booking.
2. Signed consultation completion -> personal history -> persisted completed
   state -> API restart -> same state, without exposing raw content.
3. Native and Web obtain equivalent server projection, never share locally
   cached sensitive content or independent domain stores.
4. Update name/timezone -> reload in a new browser session for same Identity ->
   durable settings; other Identity retains its own settings.
5. Expired/tampered cookie -> 401, store not called; tampered cursor -> 400.
6. Two bookings with same start -> keyset pagination does not skip or repeat.
7. DB outage -> 503, no synthetic fallback.

## Deliberately not claimed
AI concierge, entitlement delivery, recommendations, subscription accounting,
rematch, notification preferences and recorded notes require their canonical
service owners and policies; no UI placeholders are evidence of production readiness.

## Signed-session navigation and visual regression
The anonymous landing page retains its approved visual baseline: no false
"logged in" badge/link or untrusted local account state. A signed client
session receives the "Мой кабинет" navigation entry after the owner-scoped
GET succeeds. After creating the first request, the journey emits a
presentation-only refresh event; the server always remains the sole authority.
Playwright tests cover anonymous and authenticated cross-page navigation.
Visual baselines are never weakened, skipped or automatically overwritten.

## Native session transition and one-time factor isolation
A delayed history-page authorization failure used to call the previous
account's reload closure after a new account had already opened its personal
cabinet. Personal history, profile/check-in commands and deletion-factor
requests now use the same signed HTTP session and reject responses before
and after decoding if the owning view generation has changed. A replaced
account cannot reopen the previous cabinet or release the new operation lock.
The deletion presentation clears prior confirmation, one-time factor secret,
code and verified state on session changes, and clears them on denied access;
401 blocks further deletion actions until a fresh session status read.
The canonical server still owns identity, eligibility and step-up; the client
never turns a request into an erasure. The regression exercises delayed 401,
old factor delivery, and new-account access with synthetic transport. Real
physical device cookie/step-up certification remains separate.

## Exact historical Academy purchases in Web and native Personal
The existing canonical Academy bank order history and exact order status
owners are reused; the personal client does not own commerce or initiate
a payment. The Web history deep link is keyed by original order ID. The
signed account is checked before, during (expected-owner header) and after
the exact detail read. Other accounts cannot read the order. The details
show the amount, recorded order date, access and refund evidence, and
explicitly distinguish unavailable fiscal documents from payment proof.
Only the canonical eligible next action links to the existing catalog;
a linked checkout or enrollment first rechecks the exact order. Native
Personal uses the same bounded signed GET paths and clears its projection
on account and foreground changes. Existing Academy native checkout
actions also bind selected historical order IDs; a missing selected
order never falls through to a new checkout.

## Unified purchase access
The existing Personal read owner exposes a separate signed, owner-context-bound,
read-only consultation order history at GET /v1/client/personal/consultation-purchases.
It reuses the exact booking/order/payment/refund projection and scanner; no new
commercial owner, payment action or entitlement is created. Unlike the capped
upcoming and appointment history lists, purchase chronology is by immutable
order snapshot creation (`orders.captured_at`, not payment capture) and exact owner-scoped order cursor. A rescheduled consultation
keeps its original order, creation date and verified payment. A pending order
does not imply a charge or access. The Web Personal purchase hub groups existing
Academy, subscription, live and AI views, adds consultation purchases and links
to existing signed booking details. Native reads the same owner page and uses
the existing consultation authorization runtime for the selected booking. The same signed purchase endpoint accepts an exclusive
`booking_id` selector, returning zero or one matching current purchase even
when it leaves the current page. Native foreground recovery fences stale
list and exact readbacks without destroying the selected consultation,
retaining an unacknowledged private outcome retry key. Unknown access is
hidden until the exact signed read confirms it again; revoked purchases
close the selection. The consultation runtime still owns readiness, room
authorization and provider completion.
Free registrations remain separate from paid orders. Account mismatch and
hidden-page transitions clear private Personal projections, not just purchase
details. Browser, native and PostgreSQL acceptance use only synthetic data.

### Native free-event history: re-registration

The existing free-event history offers explicit re-registration for a cancelled
still-published upcoming event. It uses the same canonical conditional free
registration owner as the event card and history cancellation, not a second
registration route. The selected owner and exact cancelled registration episode
are rechecked against current signed history and registration before the one
conditional POST. A stale/newer episode, changed owner, unsupported old node,
expired start, unavailable capacity or unconfirmed readback never claims
registration. A lost acknowledgement permits only current readback; the history
must show the exact new registered episode before rendering current access.
No purchase, payment, calendar, media grant or external provider is triggered by
re-registration. The existing conditional registration owner independently
checks the current event state, capacity and server clock.

The local signed PostgreSQL/native TypeScript proof now covers cancellation and
re-registration directly from personal history, lost committed responses,
foreign owner and stale episode. The optional native-only proof executes the
actual signed HTTP owner using synthetic fixtures without a browser build;
physical-device and production acceptance remain separate.

Native paid-live history keeps an explicitly selected original reservation on the
existing signed exact `GET /v1/live-events/me/purchases/{hold}` readback, not on
ordinary list availability or cursor membership. Foreground and expiry clear
unverified detail and re-read that exact hold; retry does not execute a payment
or admission. Returning to the list resumes its own cursor. Current owner
verification before and after the detail read fences late or foreign results.
The paid live commercial browser gate requires both Native host emulation
widths and signed isolated PostgreSQL reader proofs for paid, refunded and
foreign cases; the emulation is not physical device acceptance.
