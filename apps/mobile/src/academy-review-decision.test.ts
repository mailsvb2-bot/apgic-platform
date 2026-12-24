import test from "node:test";
import assert from "node:assert/strict";
import {academyReviewDecision,academyReviewPath,academyReviewReceiptMatches} from "../../../packages/contracts/src/academy-access.ts";
const work={attempt_id:"review-1",enrollment_id:"enrollment-1",lesson_id:"lesson-1",attempt_no:1,
 response_text:"Private answer",submitted_at:"2026-01-01T00:00:00Z",rubric_version:"v1",passing_score:70,
 course_title:"Course",lesson_title:"Assessment"};
test("immutable human decision is bound to the exact attempt and rubric, and omits the private answer",()=>{
 const decision=academyReviewDecision(work,90," review/evidence ");
 assert.equal(academyReviewPath(decision),"/v1/academy/attempts/review-1/evaluate");
 assert.deepEqual(decision.input,{score:90,evidence_ref:"review/evidence"});
 assert.ok(!JSON.stringify(decision).includes("Private answer"));
 const receipt={id:"review-1",enrollment_id:"enrollment-1",lesson_id:"lesson-1",attempt_no:1,rubric_version:"v1",
  score:90,result:"PASSED",evaluated_at:"2026-01-01T01:00:00Z"};
 assert.equal(academyReviewReceiptMatches(decision,receipt),true);
 for(const wrong of [{id:"foreign"},{enrollment_id:"changed"},{lesson_id:"wrong"},{attempt_no:2},{rubric_version:"v2"},{score:89},{result:"FAILED"},{evaluated_at:""}])
  assert.equal(academyReviewReceiptMatches(decision,{...receipt,...wrong}),false);
 for(const invalid of [-1,101,NaN,1.3])assert.throws(()=>academyReviewDecision(work,invalid,"ref"));
 assert.throws(()=>academyReviewDecision(work,90," "));
});
