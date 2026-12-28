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

test("confirmed reviewer queue pins identity and exact attempt",async()=>{
 const {readConfirmedAcademyAppealQueue}=await import("../../../packages/contracts/src/academy-appeal-confirmed.ts");
 const owner="33333333-3333-4333-8333-333333333333",other="44444444-4444-4444-8444-444444444444";
 const work={...submitted,id:"11111111-1111-4111-8111-111111111111",attempt_id:"22222222-2222-4222-8222-222222222222"};
 const queue=await readConfirmedAcademyAppealQueue(async(path,body,expected)=>{
  assert.equal(path,"/v1/academy/review/appeals/confirmed-owner");assert.equal(body,undefined);assert.equal(expected,undefined);
  return {identity_id:owner,appeals:[work]};
 });
 assert.equal(queue.identity,owner);
 await assert.rejects(readConfirmedAcademyAppealQueue(async()=>({identity_id:other,appeals:[work]}),owner));
 await assert.rejects(readConfirmedAcademyAppealQueue(async()=>({identity_id:owner,appeals:[{...work,response_text:"unclaimed private"}]}),owner));
});
test("lost reviewer write acknowledgement checks exact GET only, no second mutation",async()=>{
 const {submitConfirmedAcademyAppeal,readConfirmedAcademyAppealReceipt}=await import("../../../packages/contracts/src/academy-appeal-confirmed.ts");
 const owner="33333333-3333-4333-8333-333333333333";
 const work={...claimed,id:"11111111-1111-4111-8111-111111111111",attempt_id:"22222222-2222-4222-8222-222222222222"};
 const decision=academyAppealDecision(work,"UPHELD","review/new"),command={owner,decision};
 const calls:string[]=[];
 const receipt={identity_id:owner,receipt:{id:work.id,attempt_id:work.attempt_id,state:"UPHELD",evidence_ref:"review/new",resolved_at:"2026-01-01T01:00:00Z"}};
 await submitConfirmedAcademyAppeal(async(path,body,expected)=>{
  assert.equal(path,"/v1/academy/review/appeals/"+work.id+"/confirmed-owner");assert.equal(expected,owner);
  calls.push(body===undefined?"GET":"POST");
  if(body!==undefined){assert.deepEqual(body,{attempt_id:work.attempt_id,decision:"UPHELD",evidence_ref:"review/new"});throw Error("lost");}
  return receipt;
 },command);
 await readConfirmedAcademyAppealReceipt(async(_path,body)=>{calls.push(body===undefined?"GET":"POST");return receipt;},command);
 assert.deepEqual(calls,["POST","GET","GET"]);
 for(const status of [302,307,308,400,403,404,405,409,410,422,429]){
  let count=0;
  await assert.rejects(submitConfirmedAcademyAppeal(async()=>{count++;throw Object.assign(Error("denied"),{status});},command));
  assert.equal(count,1);
 }
 await assert.rejects(readConfirmedAcademyAppealReceipt(async()=>({...receipt,identity_id:work.id}),command));
 await assert.rejects(readConfirmedAcademyAppealReceipt(async()=>({...receipt,receipt:{...receipt.receipt,attempt_id:work.id}}),command));
});

test("reviewer queue continuation requires the current identity and last visible row",async()=>{
 const {readConfirmedAcademyAppealQueue}=await import("../../../packages/contracts/src/academy-appeal-confirmed.ts");
 const owner="33333333-3333-4333-8333-333333333333",attempt="22222222-2222-4222-8222-222222222222";
 const items=Array.from({length:100},(_,i)=>({...submitted,id:`11111111-1111-4111-8111-${String(i).padStart(12,"0")}`,attempt_id:attempt}));
 const cursor="SUBMITTED:"+items.at(-1)!.id;
 const first=await readConfirmedAcademyAppealQueue(async()=>({identity_id:owner,appeals:items,next_cursor:cursor}));
 assert.equal(first.nextCursor,cursor);
 const later={...items[0],id:"22222222-2222-4222-8222-222222222223",lesson_title:"Later appeal"};
 const second=await readConfirmedAcademyAppealQueue(async(path,body,expected)=>{
  assert.equal(path,"/v1/academy/review/appeals/confirmed-owner?after="+encodeURIComponent(cursor));assert.equal(body,undefined);assert.equal(expected,owner);
  return {identity_id:owner,appeals:[later]};
 },owner,cursor);
 assert.deepEqual(second.appeals,[later]);assert.equal(second.nextCursor,undefined);
 for(const next_cursor of ["bad","UNDER_REVIEW:"+items.at(-1)!.id,"SUBMITTED:"+items[0].id])await assert.rejects(readConfirmedAcademyAppealQueue(async()=>({identity_id:owner,appeals:items,next_cursor})));
 await assert.rejects(readConfirmedAcademyAppealQueue(async()=>({identity_id:owner,appeals:[later],next_cursor:cursor})));
 await assert.rejects(readConfirmedAcademyAppealQueue(async()=>{assert.fail("must not send without current reviewer");},undefined,cursor));
});
