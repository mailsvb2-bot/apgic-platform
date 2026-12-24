import test from "node:test";
import assert from "node:assert/strict";
import {academyAppealStateLabel,academyAppealDecision,academyAppealDecisionPath,academyAppealReceiptMatches,academyAppealWorkIsValid,watchAcademyAppealQueue,type AcademyAppealReviewWork} from "../../../packages/contracts/src/academy-access.ts";

const submitted:AcademyAppealReviewWork={id:"appeal",attempt_id:"attempt",state:"SUBMITTED",course_title:"Course",lesson_title:"Lesson",original_result:"PASSED",original_score:90,rubric_version:"v1",submitted_at:"2026-01-01T00:00:00Z"};
const claimed:AcademyAppealReviewWork={...submitted,state:"UNDER_REVIEW",reason:"Review the original evaluation",response_text:"private answer",original_evidence_ref:"review/original"};
test("claim, review and exact receipt cannot mix private facts or a different attempt",()=>{
 assert.equal(academyAppealWorkIsValid(submitted),true);
 assert.match(academyAppealStateLabel("UPHELD"),/Удовлетворена/);
 assert.match(academyAppealStateLabel("REJECTED"),/Отклонена/);
 assert.match(academyAppealStateLabel("UNKNOWN"),/не подтверждён/);
 assert.equal(academyAppealWorkIsValid({...submitted,response_text:"leak"}),false);
 assert.equal(academyAppealWorkIsValid(claimed),true);
 assert.throws(()=>academyAppealDecision(submitted,"UPHELD","evidence"));
 assert.throws(()=>academyAppealDecision(claimed,"UNDER_REVIEW",""));
 const take=academyAppealDecision(submitted,"UNDER_REVIEW","");
 assert.equal(academyAppealReceiptMatches(take,{id:"appeal",attempt_id:"attempt",state:"UNDER_REVIEW"}),true);
 const resolution=academyAppealDecision(claimed,"UPHELD"," review/new ");
 assert.equal(academyAppealDecisionPath(resolution),"/v1/academy/review/appeals/appeal");
 assert.deepEqual(resolution.input,{decision:"UPHELD",evidence_ref:"review/new"});
 assert.equal(JSON.stringify(resolution).includes("private answer"),false);
 const receipt={id:"appeal",attempt_id:"attempt",state:"UPHELD",evidence_ref:"review/new",resolved_at:"2026-01-01T01:00:00Z"};
 assert.equal(academyAppealReceiptMatches(resolution,receipt),true);
 for(const wrong of [{id:"foreign"},{attempt_id:"other"},{state:"REJECTED"},{evidence_ref:"review/changed"},{resolved_at:""}])
  assert.equal(academyAppealReceiptMatches(resolution,{...receipt,...wrong}),false);
});
test("private queue authority is lost when grant revoked or stale response exposes unassigned answer",async()=>{
 for(const failure of [false,true]){
  let count=0,visible:AcademyAppealReviewWork[]=[];
  await new Promise<void>((resolve,reject)=>{
   const stop=watchAcademyAppealQueue(async()=>{
    if(count++===0)return {appeals:[claimed]};
    if(failure)throw Object.assign(new Error("revoked"),{status:403});
    return {appeals:[{...submitted,response_text:"leak"}]};
   },()=>true,list=>{visible=list;},()=>{
    visible=[];stop();resolve();
   },1,100);
   setTimeout(()=>{stop();reject(Error("authority watch failed"));},500).unref();
  });
  assert.deepEqual(visible,[]);
 }
});
