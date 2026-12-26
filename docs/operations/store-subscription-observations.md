# Normalized subscription observations

The optional inbound endpoint `POST /v1/store-subscription-provider-webhooks`
is **disabled by default** (`APGIC_STORE_LIFECYCLE_WEBHOOK_ENABLED` must be
explicitly `true`). It is not Apple's or Google's native receipt verification
endpoint, a payment executor, or a store-management replacement. It accepts
only an operator-trusted, separately certified store adapter's normalized
Ed25519 envelope using the existing connector key resolver. No native store
adapter certification or real provider invocation is implied by these tests.

Use the existing connector envelope with `stream_id` set to
`store-subscription/<canonical entitlement UUID>`, monotonically contiguous
connector sequence, and immutable external event ID. The signed payload is a
JSON object with exactly these fields:

- `entitlement_id` — existing canonical subscription entitlement UUID.
- `original_transaction_id` — exact original verified store transaction ID.
- `external_transaction_id`, `subscription_ref`, `provider_evidence_ref` —
  opaque provider-attested references (no credentials or personal data).
- `provider_sequence` — positive monotonic source sequence.
- `event_type` — only `GRACE_STARTED`, `HOLD_STARTED`, or `EXPIRED`.
- `occurred_at` — exact provider observation time, matching signed envelope
  time, never an inferred period end or a future billing date.

The current signed connector, original verified purchase, routed certified
store provider and entitlement must agree. First binding must name the exact
original verified transaction and provider; existing subscription references
cannot be reassigned. Missing connector sequence returns a retryable conflict
and leaves no receipt; retry after the preceding event. A successful response
distinguishes receipt handling (`delivery_decision`) from lifecycle application
(`lifecycle_applied`, `reason_code`). An old provider observation is not applied
to rights or notifications even if its connector receipt is acknowledged.
No renewal, cancellation, refund, charge or ledger mutation is admitted by
this endpoint.

The existing canonical lifecycle projection atomically creates an immutable,
owner-bound notification intent only when the exact signed applied observation
supports the current lifecycle state. Historic DB-only evidence is not
backfilled as a signed observation. External transport is deliberately blocked:
no email, SMS, push or read proof exists. The user cabinet and mobile reader
expose current evidence and the existing original store management link;
the admin registry and operations count expose blocked intents. The actual
store-certified connector and notice-specific delivery adapter remain
separate prerequisites before activation. Do not enable the inbound flag on a
deployed system merely because these isolated synthetic tests pass.
