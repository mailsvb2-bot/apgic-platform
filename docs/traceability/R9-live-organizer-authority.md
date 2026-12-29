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
