# R9 Live organizer authority and exact workspace scope

The existing live-event owner is the only authority for organizer operations.
Previously owner list, attendance, media setup, room and participant roster,
and lifecycle writes checked different subsets of current organization
ownership; a restricted account could retain organizer-only operations.
They now share the active ownership, membership, organization, account and
deletion predicate. Private multi-read lists and aggregates are read in one
consistent transaction. Local writes use the existing organization lock and
identity restriction lock before applying the existing transition.
Participant and public read semantics remain separate.

The organizer Web uses explicitly versioned owner routes (the same handlers
and SQL owner), with signed identity and organization fences. An older
deployment cannot silently execute a request without the new exact owner
guard. Changing account, organization, or backgrounding the browser closes
all private projections and discards late responses. The same choice does not
invalidate the scope. Host admission uses the shared short-lived UCR grant
validation; a fresh signed organizer scope read precedes explicit opening,
and no reusable media capability is rendered as a DOM link.

A draft acknowledgement lost while the same form is open is recovered by
explicit retry of the original idempotency key and body, not a new mutation.
Both the old and versioned draft POST have exact same-origin normalization
through the existing Next-to-API proxy. This does not claim draft recovery
after browser closure, media service readiness, real paid service delivery,
bank execution, or production/device acceptance.

Acceptance uses only isolated PostgreSQL, a local synthetic media provider,
and real Web browser contexts. Existing free-registration and synthetic
paid-event contracts remain unchanged; no provider call or money movement
is performed outside the test environment.

### Bounded private organizer history

The existing organizer authorization predicate and `liveEventByID` projection
continue to own private DRAFT, PUBLISHED, LIVE, COMPLETED and CANCELLED events.
The signed `/owner-v1` list accepts a bounded `limit`, an owner-bound `after`
anchor or an exact `selected` event. The current immutable start time and event
UUID define the same descending-start/ascending-ID order as the legacy list.
A foreign/missing anchor conflicts; an exact private selection cannot return
an event from another organization. Both are read-only repeatable-read
operations. The page marker prevents an old node's unpaged response from
being accepted as a confirmed new page. A current owner may browse prior
pages or open the exact newly created draft regardless of its start date.
Page/account/organization changes discard prior card presentation and sensitive
per-event state; a host preflight reads the same exact current private card,
without changing the existing provider admission/lifecycle requirements.

The synthetic signed PostgreSQL proof exercises 253 owner events including
identical timestamps, all history pages in exact SQL order, foreign cursor and
selection, missing/switched/restricted owner, and retained cancelled history.
The optional real Web proof navigates phone/desktop pages, reads attendance
without contacting a provider, cancels local free drafts, checks previous pages,
changes account and confirms an exact new private draft. This is not a real
media session or financial operation or production acceptance.
