# Paid live-event reservation and late refund recovery

The native and Web event detail use the existing signed seat-hold owner.
Reservation is explicitly not payment. Both display the canonical current seat,
pending payment/capture and refund evidence; no client infers payment or creates
access. The signed account is fenced by `X-Live-Identity`. New clients cancel
the exact previously read hold with `X-Live-Hold`, so a delayed request cannot
cancel a later reservation. Old clients retain their prior API compatibility.
The same-origin Web proxy checks the public Origin before forwarding the
normalized internal Origin; a foreign browser Origin is rejected.

Late capture after a cancelled or expired seat creates the existing canonical
full original refund request in the same capture transaction. Its worker
selection now includes only that exact approved policy, proven capture, closed
seat, original routed bank/terminal and no admitted registration. Academy and
consultation refund flags cannot enable event requests. Dedicated
`APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED=true` is default off; it must only be
configured after the operator has authorized the same original provider
credentials, finance worker and signed bank webhook/readback. This is not
authorization to enable a real worker or make a payment.

The pre-existing worker claims REQUESTED→SENT before a single Cancel call.
An uncertain response remains SENT without retrying Cancel; only independent
signed REFUNDED and bank GetState proof confirms the durable reversal.
The existing admin refund queue and diagnostic readback continue to show that
request and ambiguity. Immediate exact event refund counters distinguish
REQUESTED from SENT/PENDING/AMBIGUOUS without waiting for the generic stale
queue threshold. The isolated test transport checks the literal outgoing
request is tied to the original attempt/payment and simulates a timeout; no
bank network call or real funds are used.

## Explicitly blocked scope

The ongoing paid-event checkout and delivery are not released. The current
Commerce and live event SQL owners deliberately reject actual Init of an
event order, LIVE/COMPLETED for paid events, and cancellation of already
admitted paid registrations. There is no approved registered-attendee
cancellation/refund policy or verified provider/media production acceptance in
this change. Do not reinterpret a temporary reserve, a signed isolated capture,
a seller credential or a successful CI as permission to enable paid checkout or
issue a payment. Those boundaries remain closed while the missing owner and
provider lifecycle are completed. The event refund flag recovers only existing
exactly proven late-capture obligations, not arbitrary event refunds.
