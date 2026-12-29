# R3 participant consultation timeline, Web/iOS/Android

The canonical signed participant timeline existed in the Web booking and
specialist workspace, but the native consultation workspace had no way to
read historical provider facts or recovery decisions. The new native panel
uses the same read-only HTTP operation and optional current-participant
fence already used by the native consultation client. It cannot issue a
room, acknowledge readiness, mutate a booking, dispatch a payment/refund,
or change participant permissions. The existing PostgreSQL owner remains
unchanged.

Both interfaces validate the exact booking identifier, canonical state,
ordered provider history and recovery records before displaying them;
unknown or malformed responses, denied and absent timelines are distinct.
Neither renders raw provider evidence references or uses a recovery record
to infer actual payment or booking mutation. A terminal technical failure
explains that a separate confirmed follow-up is required. Switching the
current booking/account, backgrounding the view, or initiating a new read
invalidates historical projections and late asynchronous replies.

Acceptance: the existing signed provider recovery/terminal/restart test
checks the immutable PostgreSQL timeline with current participant fence;
optional real local signed native transport and production Next browser
harness exercises read-only recovery history, current owner and foreign
session on desktop/mobile. Native unit and browser-only mock assertions
cover invalid responses, technical-failure presentation and stale reads.
Real native hardware/media/network/provider operation remains unproven.
