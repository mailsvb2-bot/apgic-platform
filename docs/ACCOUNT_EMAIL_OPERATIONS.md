# Permanent APGIC email accounts

The existing UUID and session owner remain canonical. Registration sends an expiring
mailbox proof before choosing a password. Existing users must initiate and complete
attachment on the same authenticated device. No account merge or automatic owner grant.

Configure authenticated implicit TLS SMTP in the existing protected environment file:
APGIC_SMTP_ADDRESS (host:465), APGIC_SMTP_USERNAME, APGIC_SMTP_PASSWORD,
APGIC_SMTP_FROM. Do not put credentials in Git, command arguments, or chat.
When SMTP is absent, email registration and recovery are unavailable.

Owner enrollment: the operator independently verifies the approved owner and the
confirmed email, then uses the existing specialist-moderator-admin and platform-admin
tools with -verified-email, -approved-by and -approval-ref. Provision the moderator
factor first and deliver the TOTP secret through a protected channel. Do not log it.
Granting authority invalidates old durable sessions. Owner login requires password
and a fresh TOTP. Public registration never grants authority.

Mobile uses the same server endpoints and cookie jar. A proof can be pasted from
the email into the native account panel; legacy attachment must be completed on
the device that initiated it. Test real iOS/Android cookie persistence and reset,
real SMTP delivery, and owner enrollment before release. Guest browsing/legacy
flows remain supported; mandatory registration at transactional admission is a
separate rollout requiring contract and migration acceptance.
