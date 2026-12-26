# Specialist consultation finance history

The existing Finance projection remains the only source of settlement and payout
status. The signed, no-store, bounded consultation-order history endpoint
`GET /v1/finance/specialist/orders` returns the session specialist's identity,
immutable order economics, payment/refund effects, the canonical settlement and
payout status and, only where the corresponding current verified status exists,
the provider evidence occurrence times.

The same current evidence selector used by the per-order Finance status selects
these timestamps. A bank acceptance (INIT) is not execution. A verified final
GET_STATE can establish payout; a contradictory final observation removes the
current payout confirmation and date, without erasing either historical fact.
A later compatible evidence observation may have a later timestamp than another
previous observation; these dates are not a reconstructed cash-flow ledger.

Web and native clients bind the page to the current signed personal owner before
and after reading it, suppress stale results on session/visibility changes, and
render the same state descriptions. The server independently checks canonical
account restrictions/deletion state and seller ownership of the pagination cursor.
Buyer identity, bank references, raw provider payloads and private credentials
are not in this response.

No funds are stored, transferred or released by rendering the history. This
consultation-specific history does not prove a direct Academy or event payout,
a fiscal receipt, or successful external provider activation. Fiscal receipt
retrieval requires an independently verified fiscal artifact and authorized
provider contract; payment/settlement evidence is not a fiscal receipt.

The isolated signed synthetic finance test uses the real API and PostgreSQL
canonical owner with no running workers or external provider calls. It exercises
forged, premature, contradictory and wrong-amount evidence, exact owner/foreign
readback, and restricted account access. The optional real production-build
browser/native-reader harness tests the paid and conflict projections against
that same isolated backend, not an external bank or device.
