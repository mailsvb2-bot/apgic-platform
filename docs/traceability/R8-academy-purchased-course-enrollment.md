# R8 exact historical purchase to enrollment (Web and native Academy)

The native purchase history exposed a server-verified `OPEN_COURSE` result but
could only check payment status. A course outside the first public catalog page
had no native purchase-to-learning action. The Web historical link also needed
an exact entitlement fence at the enrolling mutation, not just before it.

The explicit native history action and Web historical course selection reuse
signed order history and exact order detail, recheck current owner and selected
course, then call the existing Academy enrollment owner through the dedicated
conditional `/enroll-purchase` route. The route accepts only the captured order
and matching active entitlement of that buyer and course; the existing owner
performs the enrollment in the same transaction. No alternative free or paid
entitlement may substitute, no checkout/retry is initiated, and an older node
without the conditional route fails closed. Repeated explicit successful opens
return the same valid enrollment; the existing learning readback and authority
lifecycle still govern lessons and progress. Browser origin and native owner
headers remain required as applicable. Ordinary free and existing non-bank
entitlement enrollment is unchanged.

Acceptance: canonical signed synthetic PostgreSQL order recovery test checks
wrong order, wrong entitlement, foreign owner, missing owner header, foreign
origin, before capture, pending and verified refund, and exact replay; no extra
provider operation. Optional real native request helper and Next Chromium
browser test opens a previously verified paid course outside the first 100
catalog results and verifies actual lesson access on mobile and desktop, then
verifies refund prevents reopening. The browser regression proves stale
session abort and mixed-version 404 without unfenced fallback. No real payment,
refund, bank, physical-device or production deployment is claimed.
