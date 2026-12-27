import test from "node:test";
import assert from "node:assert/strict";
import {requireAssessmentSnapshot,createAssessmentIntent,confirmAssessment,confirmAssessmentAppeal,type AssessmentSnapshot,type AssessmentRequest} from "../../../packages/contracts/src/academy-assessment-readback.ts";
const ids=Array.from({length:6},(_,i)=>`00000000-0000-4000-8000-00000000000${i}`);
const [owner,enrollment,lesson,attempt,appeal,foreign]=ids;
const original:AssessmentSnapshot={identity_id:owner,enrollment_id:enrollment,lesson_id:lesson,can_submit:true,next_attempt_no:1,attempts:[],appeals:[]};
const graded={id:attempt,enrollment_id:enrollment,lesson_id:lesson,attempt_no:1,result:"FAILED" as const,submitted_at:"2026-01-01T00:00:00Z"};
test("foreign, noncontiguous and leaked content rejected",()=>{
 assert.throws(()=>requireAssessmentSnapshot({...original,identity_id:foreign},owner,enrollment,lesson),e=>(e as {status:number}).status===403);
 assert.throws(()=>requireAssessmentSnapshot({...original,attempts:[{...graded,attempt_no:2}]},owner,enrollment,lesson));
 assert.throws(()=>requireAssessmentSnapshot({...original,attempts:[{...graded,response_text:"private"}]},owner,enrollment,lesson));
});
test("lost acknowledgement retains original ordinal/body and verified grading",async()=>{
 const intent=createAssessmentIntent(original,"  first  ");assert.equal(intent.expected_attempt_no,1);
 let calls=0;const request:AssessmentRequest=async(_path,body,identity)=>{
  assert.equal(identity,owner);
  if(body){calls++;assert.deepEqual(body,{response:"first",expected_attempt_no:1});if(calls===1)throw Error("lost");return graded}
  return {...original,next_attempt_no:2,attempts:[graded]};
 };
 await assert.rejects(confirmAssessment(request,intent),/lost/);
 const confirmed=await confirmAssessment(request,intent);assert.equal(confirmed.confirmed.result,"FAILED");assert.equal(calls,2);
 assert.equal(createAssessmentIntent(confirmed.snapshot,"second").expected_attempt_no,2);
 assert.throws(()=>createAssessmentIntent({...original,attempts:[{...graded,result:"PASSED"}]},"another"));
});
test("exact readback required; appeal replay matches only same prior reason",async()=>{
 const snapshot={...original,next_attempt_no:2,attempts:[graded]};
 await assert.rejects(confirmAssessment(async(_p,b)=>b?graded:original,createAssessmentIntent(original,"answer")));
 const record={id:appeal,attempt_id:attempt,state:"SUBMITTED",reason:"Synthetic review request",submitted_at:"2026-01-01T00:00:00Z"};
 const request:AssessmentRequest=async(_p,b)=>{if(b)throw Error("lost");return {...snapshot,appeals:[record]}};
 assert.equal((await confirmAssessmentAppeal(request,snapshot,attempt,record.reason)).confirmed.id,appeal);
 await assert.rejects(confirmAssessmentAppeal(request,snapshot,attempt,"Different review request"),/lost/);
});

test("an explicit owner denial does not allow appeal readback to restore private state",async()=>{
 const snapshot={...original,next_attempt_no:2,attempts:[graded]};
 for(const status of [401,402,403,404]){
  let calls=0;
  await assert.rejects(confirmAssessmentAppeal(async()=>{calls++;throw Object.assign(Error("denied"),{status})},snapshot,attempt,"Synthetic review request"),e=>(e as {status:number}).status===status);
  assert.equal(calls,1);
 }
});
