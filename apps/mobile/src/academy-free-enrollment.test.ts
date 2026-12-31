import test from "node:test";
import assert from "node:assert/strict";
import {confirmFreeEnrollment,freeEnrollmentIntent,FreeEnrollmentUnconfirmed} from "../../../packages/contracts/src/academy-free-enrollment.ts";
const owner="11111111-1111-4111-8111-111111111111",course="22222222-2222-4222-8222-222222222222",version="33333333-3333-4333-8333-333333333333";
const intent=freeEnrollmentIntent(owner,course,version);
const receipt={id:"44444444-4444-4444-8444-444444444444",entitlement_id:"55555555-5555-4555-8555-555555555555",identity_id:owner,course_id:course,version_id:version,state:"ACTIVE",access_state:"ACTIVE"};
test("lost free enrollment acknowledgment recovers exact receipt with one write and one read",async()=>{
 const calls:unknown[]=[];
 assert.deepEqual(await confirmFreeEnrollment(intent,async(path,body,headers)=>{calls.push({path,body,headers});if(body)throw Error("transport");return receipt},()=>true),receipt);
 assert.deepEqual(calls,[{path:"/v1/academy/courses/"+course+"/enroll-free",body:{version_id:version},headers:{"X-Academy-Identity":owner}},{path:"/v1/academy/courses/"+course+"/enroll-free?version_id="+version,body:undefined,headers:{"X-Academy-Identity":owner}}]);
});
test("stale selected version never substitutes nor tries a read or a write again",async()=>{
 let n=0;await assert.rejects(confirmFreeEnrollment(intent,async()=>{n++;throw Object.assign(Error("stale"),{status:409})},()=>true),{status:409});assert.equal(n,1);
});
test("failed read is explicitly pending, manual recovery only reads, foreign receipt denied",async()=>{
 await assert.rejects(confirmFreeEnrollment(intent,async()=>{throw Error("transport")},()=>true),FreeEnrollmentUnconfirmed);
 let n=0;await assert.rejects(confirmFreeEnrollment(intent,async(_path,body)=>{n++;assert.equal(body,undefined);return {...receipt,version_id:course}},()=>true,true),{status:403});assert.equal(n,1);
});
test("session changes suppress recovery and stale success",async()=>{
 let current=true,n=0;assert.equal(await confirmFreeEnrollment(intent,async()=>{n++;current=false;throw Error("transport")},()=>current),null);assert.equal(n,1);
 assert.equal(await confirmFreeEnrollment(intent,async()=>{throw Error("unexpected")},()=>false),null);
});
