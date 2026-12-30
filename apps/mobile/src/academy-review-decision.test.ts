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

import {confirmAcademyGrade,requireAcademyReviewQueue,academyReviewQueuePagePath} from "../../../packages/contracts/src/academy-review-confirmation.ts";
const author="11111111-1111-4111-8111-111111111111",attemptID="22222222-2222-4222-8222-222222222222",enrollmentID="33333333-3333-4333-8333-333333333333",lessonID="44444444-4444-4444-8444-444444444444";
const signedWork={...work,attempt_id:attemptID,enrollment_id:enrollmentID,lesson_id:lessonID};
const exactDecision=academyReviewDecision(signedWork,90,"review/exact");
const grade={id:attemptID,attempt_id:attemptID,course_title:"Course",lesson_title:"Assessment",attempt_no:1,rubric_version:"v1",original_result:"PASSED",original_score:90,decision:"PASSED",decided_at:"2026-01-01T01:00:00Z",evidence_ref:"review/exact"};
test("teacher lost ACK resolves exact grade/evidence via canonical history with one POST",async()=>{
 let writes=0,reads=0,committed=false;
 const result=await confirmAcademyGrade(async(path,body,owner)=>{
  assert.equal(owner,author);
  if(body!==undefined){writes++;assert.ok(path.endsWith("/evaluate/confirmed-owner"));assert.deepEqual(body,exactDecision.input);committed=true;throw Error("lost committed grade ACK");}
  if(path.includes("/review/history?")){reads++;assert.ok(committed);return {identity_id:author,kind:"GRADE",items:[grade]};}
  return {identity_id:author,attempts:[signedWork]};
 },exactDecision,author,()=>true);
 assert.equal(result.evidence_ref,"review/exact");assert.equal(writes,1);assert.equal(reads,1);
});
test("teacher checks an ambiguous decision read-only and refuses different evidence or owner",async()=>{
 for(const row of [{...grade,evidence_ref:"other"},{...grade,original_score:89},{...grade,decided_at:"invalid"}]){
  let writes=0;await assert.rejects(confirmAcademyGrade(async(_path,body)=>{if(body!==undefined)writes++;return {identity_id:author,kind:"GRADE",items:[row]};},exactDecision,author,()=>true,true));assert.equal(writes,0);
 }
 assert.throws(()=>requireAcademyReviewQueue({attempts:[signedWork]}));
 assert.throws(()=>requireAcademyReviewQueue({identity_id:attemptID,attempts:[signedWork]},author));
 assert.equal(requireAcademyReviewQueue({attempts:[]}).attempts.length,0);
});

test("queue continuation and exact selection cannot be mixed; grade preflight selects beyond first page",async()=>{
 const rows=Array.from({length:100},(_,i)=>({...signedWork,attempt_id:`00000000-0000-4000-8000-${String(i+1).padStart(12,"0")}`}));
 const after=rows.at(-1)!.attempt_id;
 assert.equal(requireAcademyReviewQueue({identity_id:author,attempts:rows,next_cursor:after},author).next_cursor,after);
 assert.throws(()=>requireAcademyReviewQueue({identity_id:author,attempts:rows,next_cursor:attemptID},author));
 assert.throws(()=>requireAcademyReviewQueue({identity_id:author,attempts:[rows.at(-1)]},author,after));
 assert.throws(()=>academyReviewQueuePagePath(after,attemptID));
 let writes=0;
 await confirmAcademyGrade(async(path,body)=>{if(body!==undefined){writes++;throw Error("lost");}if(path.includes("/review/history?"))return {identity_id:author,kind:"GRADE",items:[grade]};assert.equal(path,academyReviewQueuePagePath("",attemptID));return {identity_id:author,attempts:[signedWork]};},exactDecision,author,()=>true);
 assert.equal(writes,1);
});
