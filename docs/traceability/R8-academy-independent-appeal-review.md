# Academy: learner assessment appeal to independent reviewer

The existing learner submission API, assessment appeal table, independent
reviewer grant, SQL transition guard and canonical outbox remain authoritative.
This closes their previously missing reviewer discovery and user-facing
execution path. Web, Android and iOS Academy surfaces open the same private
queue only on request. The active independent grant is checked on every
queue read and command; learner/course author cannot see or adjudicate their
own case even if separately granted reviewing rights.

Unassigned entries have only case metadata; the learner's reason, answer and
original evaluation evidence become available only to the reviewer who has
claimed the appeal. Claim and terminal decisions serialize through the existing
appeal row, preserve its original submission and academic evaluation, and
return a receipt from the committed row. An exact same decision can recover a
lost reply without another outbox event; contradictory or foreign decisions are
rejected. The learner sees the canonical appeal state and an explanation that
the original grade remains in recorded history.

The existing isolated signed Academy PostgreSQL proof now includes the
complete appeal case, authenticated reviewer access, removal of private
material before assignment, exact claim/review retry after process restart,
grant revocation, unchanged grade and exactly two review events. Browser
desktop/tablet/phone fixtures and native shared-contract tests cover the
presentation and ambiguous transport path; these are not physical-device,
live operator provisioning, production deployment, or a claim that the
overall v7 canon is complete.
