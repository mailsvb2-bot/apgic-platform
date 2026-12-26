# Consultation package commercial policy readiness

The existing organization/product owner can explicitly configure an immutable
package terms revision: price, currency, consultation offer, quantity, validity
and optionally one proposed amount per consultation. The breakdown is planning
evidence in minor RUB units only; the precise number of positive values and
their sum must equal the package terms. It is not a price allocation to a
particular booking, a cancellation policy, provider evidence, settlement or
permission to open checkout. No default allocation is inferred from the
ordinary consultation's price or from arithmetic division of package price.

Existing signed owner and client readback includes the same historical terms
revision. A new revision cannot alter a prepared quote or its planning
breakdown. An omitted plan remains unconfigured, including historical terms.

| Readiness dependency | Existing owner and evidence | Package status |
|---|---|---|
| Catalog terms and price plan | OrganizationProduct, product and specialist offer, migration 190/191/192 | Nonbinding configuration only |
| Buyer cancellation / unused or partially used package refund / no-show / expiration | Booking refund transaction owner: `account_deletion_bank_refunds.go`, signed exact captured order and specialist deletion/undelivered booking/no-show conditions | Package-specific approved rules absent; ordinary consultation rules must not be copied |
| Payment acceptance | `consultation_bank_checkout.go` requires one exact live booking hold and authoritative seller, method, route and current provider health | No package-specific order or verified capture path |
| Service authorization and unit reservation/consumption | `consultation_provider.go` and booking-specific authorization require confirmed exact booking/payment evidence; paid reschedule preserves that existing booking | No unit entitlement or consumption; never create a fake per-booking capture |
| Settlement, commissions, fiscal responsibility and refund reversal | `finance.go` derives settlement from immutable verified order economics and completed fulfillment | No approved price allocation to an actual delivered booking or duplicate-settlement prevention for a package order; planning amounts are not settlement inputs |

No package order, payment attempt, booking, reservation, entitlement, payout or
bank request is created by these terms. The product-level hard order guard
continues to reject all package checkout until the above dependencies are
closed in the existing owners. No external API or production payment is used
for the isolated signed PostgreSQL and browser tests.
