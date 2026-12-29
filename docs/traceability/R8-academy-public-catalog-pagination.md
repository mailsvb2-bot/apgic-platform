# R8 Academy public course catalog — continuation and exact public link

The previous canonical read returned only 100 published courses. A learner
could not discover an older/later course or recover an exact public course
link beyond that cap. The same Academy owner now exposes bounded continuation
and exact public selection on `GET /v1/academy/courses`, without a new store or
commerce flow. Response fields remain compatible for preceding clients.

The existing public projection and Commerce eligibility predicate are shared
by the initial page, continuation, and exact public read. Ordering remains
`(title, id)`, with a partial read-side index for published courses. The public
cursor binds the visible anchor's ID and title digest. One repeatable-read
snapshot verifies the anchor and produces the next page, rejecting hidden or
retitled anchors. A continuation echoes the requested cursor so a newly
deployed client cannot interpret an older server's initial list as another page.
Exact selection fails if not currently public; a preceding server's initial
page can prove only a course actually present there.

Web and native navigate bounded pages; a failed continuation clears the
unconfirmed page and requires explicit catalog refresh. A Web link to a
course outside the initial page reads exactly that published course. Enrollment,
checkout, signed owner and verified entitlement checks still use existing
owners. Catalog reads do not create enrollments, orders, financial operations
or disclose lesson contents.

Acceptance: isolated PostgreSQL with 101 visible courses including equal
titles, hidden draft and unpublished paid offer; initial/next/exact pages,
tampered/hidden anchors, invalid query, refresh and privacy boundary. The
first-party browser matrix covers page controls and stale refresh. The
opt-in real local browser harness also verifies signed enrollment in the
101st free course through actual Web and canonical PostgreSQL, and the same
native catalog contract. This is not a claim of physical-device or
production deployment.
