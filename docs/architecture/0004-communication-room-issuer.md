# ADR 0004 — R3 scoped room issuer / fail-closed provider boundary

- `APGIC_COMM_ISSUER_URL`: trusted HTTPS provider-neutral room issuance endpoint (versioned `apgic.room-join.v1` POST), `APGIC_COMM_ISSUER_TOKEN`: service credential, `APGIC_COMM_JOIN_ORIGIN`: exact allowed HTTPS room origin.
- `APGIC_COMM_JOIN_PROVIDER_INSTANCE_ID`: APGIC-owned active COMMUNICATION_PROVIDER connector UUID, `APGIC_COMM_JOIN_POLICY_VERSION`: explicit persisted version of `communication_access_policy_versions`.
- APGIC validates authenticated participant, canonical confirmed booking, **latest active** booking-access entitlement, booked time/policy and configured provider. Missing any prerequisite blocks the join. Issuer calls are scoped `ROOM_JOIN`, short-lived, idempotency keyed; HTTP redirects are blocked.
- Successful provider issuance is still not call completion. APGIC atomically stores `communication_join_authorizations` referencing the provider's opaque credential reference. No room URI, bearer token, transcript or media key is stored. After DB guard failure, the grant is withheld from client; no payment is charged.
- Signed `JOINED/STARTED/ENDED` provider events continue to own authoritative attendance and completion. Production proof requires a configured certified provider, issuer interoperability and real two-party call (WEB + IOS + ANDROID) with reconnect and disaster recovery. A synthetic test is insufficient.
- The connector contract supports any external media service implementing the scoped contract; APGIC does not import UCR internals or share a donor's DB.

Issuer response:
```json
{"provider_credential_ref":"opaque/non-secret/reference", "join_uri":"https://media.example/room?token=short-lived", "expires_at":"2026-10-12T12:35:00Z"}
```

## Expiry and retry invariants

Join credentials must expire no later than **all three** limits: `now + MaxCredentialTTL`, booking policy join-window closure and current entitlement expiry. Browser retries reuse the same opaque idempotency key after network uncertainty; an acknowledged successful grant clears it. Native callers must likewise preserve their idempotency key across retries. Verified by `TestJoinCredentialNeverOutlivesEntitlementOrJoinWindow` and the cross-surface browser scenario.

## UCR one-to-one grant adapter (isolated staging acceptance only)

The optional `APGIC_COMM_UCR_TEST_ENABLED=1` path uses the existing UCR
conference transport instead of the generic HTTP issuer. It requires the
STAGING environment, canonical PostgreSQL, the exact configured active
communication connector UUID/policy, and no competing generic issuer URL,
token, or origin. It uses the existing `APGIC_UCR_CONFERENCE_URL`,
`APGIC_UCR_MACHINE_BEARER`, `APGIC_UCR_INTEGRATION_ID`,
`APGIC_UCR_CONNECTOR_INSTANCE_ID`, and `APGIC_UCR_JOIN_ORIGIN` transport
configuration; never configure credentials in source or logs. It is not
enabled by default and rejects PRODUCTION.

Only the canonical booking snapshot supplies the tenant, two booked identities,
schedule, and join window; APGIC rechecks that exact context after provider I/O
and inside the final booking lock. UCR owns the durable room identity under
the distinct R3 booking namespace. The exact two identities and schedule are
bound by immutable provider metadata, and the adapter resolves current room
state before issuing each separately-authorized, single-use grant. A provider
room with a conflicting binding, third admitted participant, expired lease,
or closed live entry fails closed. The fixed 30-second grant TTL preserves
exact provider idempotency; an insufficient remaining authorization lease
is refused instead of being extended. Existing generic issuer behavior and
R9 group registration remain separate.

This implements the grant-side integration, not the signed live lifecycle
bridge. A grant or provisioned Call is not evidence of audible conversation,
attendance, completion, settlement, or other money effects. The lifecycle
bridge and actual isolated two-device acceptance remain mandatory before
production activation; no external provider or production financial action
is authorized by the synthetic transport tests.

The integrated isolated PostgreSQL contract
`TestConsultationJoinUCRAdapterPostgresTwoRoles` sends real signed HTTP
requests through the APGIC consultation endpoint and this exact UCR adapter
to a synthetic local provider. Both booked roles receive distinct grants
for the same room, replay does not add provider or APGIC authorizations,
a foreign participant receives 404 without contacting the provider, and
the database records no fabricated consultation lifecycle. The companion
PostgreSQL test verifies authority changes during issuance and after
reinstatement. Neither test represents a real media call.

## Scoped provider transport attendance readback

The existing R9 UCR attendance reader now checks the exact requested provider,
integration, tenant, conference and participant response identity before it
returns any participation evidence. Missing, fractional or contradictory
counts and timestamps are unavailable rather than a made-up zero or another
participant's media observation. The existing append-only R9 snapshot records
the separately authenticated reconnect count; a reconnect may produce another
MediaReady without fabricating a new Join. The constraint remains bounded by
Join + Reconnect, and a waiting-room-only record still cannot become a
media-ready snapshot. The additive column defaults to zero for older
snapshots/writers. None of these facts authorizes R3 consultation completion,
payment, settlement, or proof of decoded media.

## Exact shared UCR response contract

The R3 and R9 adapters share a bounded single-object JSON response decoder
that preserves integer syntax before checking schedule, capacity and grant
evidence. The returned room must bind the configured provider and integration,
canonical tenant, external event identity, mode and exact requested schedule.
The participant and device responses must echo the requested external
identity. A group or consultation grant requires an opaque session reference,
a single fragment-only join credential on the configured HTTPS origin, and
an exact integer expiry within the requested TTL and any shorter APGIC
authorization. Unrepresentable consultation schedule precision is rejected
instead of being silently rounded. These are admission and transport
validation rules, not a way to extend the active conference session, attest
decoded media or create a commercial outcome.

The same exact R3 room policy validator applies before enrollment, immediately before grant issuance, and before/after specialist activation. Unknown entry or microphone mute state cannot be treated as an affirmative room/participant policy. Provider JSON with duplicate object keys (including nested and escaped keys) is rejected without interpreting or exposing either conflicting value.
