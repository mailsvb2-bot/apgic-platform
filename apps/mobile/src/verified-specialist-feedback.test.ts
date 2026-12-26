import test from "node:test";
import assert from "node:assert/strict";
import {parseVerifiedFeedback,readVerifiedFeedback,submitVerifiedFeedback,verifiedFeedbackPath,type FeedbackRequest} from "../../../packages/contracts/src/verified-specialist-feedback.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
const actor="11111111-1111-4111-8111-111111111111",booking="22222222-2222-4222-8222-222222222222",id="33333333-3333-4333-8333-333333333333";
const personal={identity_id:actor,as_of:"2026-12-26T00:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const initial={identity_id:actor,booking_id:booking,eligible:true};
const receipt=(rating:number,state:"PENDING"|"APPROVED"|"REJECTED"|"WITHDRAWN"="PENDING")=>({identity_id:actor,booking_id:booking,eligible:false,feedback:{id,rating,state,submitted_at:"2026-12-26T00:05:00Z"}});
const ok=(value:unknown)=>({status:200,ok:true,value});
test("rating view rejects foreign owner, wrong booking, contradictions and private fields",()=>{
 for(const bad of [{...initial,identity_id:id},{...initial,booking_id:id},{...receipt(4),eligible:true},{...receipt(8)},{...receipt(4),feedback:{...receipt(4).feedback,reviewer_ref:"private"}},{...receipt(4),private_outcome:"private"}])assert.throws(()=>parseVerifiedFeedback(bad,actor,booking),/FEEDBACK_INVALID/);
 for(const state of ["PENDING","APPROVED","REJECTED","WITHDRAWN"] as const)assert.equal(parseVerifiedFeedback(receipt(4,state),actor,booking).feedback?.state,state);
});
test("lost POST acknowledgement is recovered from signed owner readback; exactly one write",async()=>{
 let stored=false,writes=0;
 const send:FeedbackRequest=async(path,method,identity,body)=>{
  if(path==="/v1/client/personal")return ok(personal);
  assert.equal(identity,actor);
  if(method==="POST"){writes++;assert.deepEqual(JSON.parse(body!),{booking_id:booking,rating:4});stored=true;throw new Error("NETWORK");}
  assert.equal(path,verifiedFeedbackPath(booking));return ok(stored?receipt(4):initial);
 };
 const view=await readVerifiedFeedback(send,booking,()=>true,actor);
 const final=await submitVerifiedFeedback(send,view,4,()=>true);
 assert.equal(final.feedback?.rating,4);assert.equal(writes,1);
});
test("unknown write never repeats; historical owner receipt wins over attempted changed rating",async()=>{
 let writes=0;
 const unknown:FeedbackRequest=async(path,method)=>{if(path==="/v1/client/personal")return ok(personal);if(method==="POST"){writes++;return {status:503,ok:false,value:null};}return ok(initial);};
 await assert.rejects(submitVerifiedFeedback(unknown,initial,5,()=>true),/FEEDBACK_UNCONFIRMED/);
 assert.equal(writes,1);
 const existing:FeedbackRequest=async(path,method)=>{if(path==="/v1/client/personal")return ok(personal);if(method==="POST")writes++;return ok(receipt(3,"APPROVED"));};
 assert.equal((await submitVerifiedFeedback(existing,initial,5,()=>true)).feedback?.rating,3);assert.equal(writes,1);
});
test("owner changes before or after read fail closed and never POST",async()=>{
 let reads=0,writes=0;
 const changed:FeedbackRequest=async(path,method)=>{if(path==="/v1/client/personal")return ok(++reads===1?personal:{...personal,identity_id:id});if(method==="POST")writes++;return ok(initial);};
 await assert.rejects(submitVerifiedFeedback(changed,initial,5,()=>true),/FEEDBACK_SESSION_LOST/);
 assert.equal(writes,0);
});
test("native signed transport admits only the exact feedback POST and preserves identity fence",async()=>{
 const session={baseURL:"https://ci.example.invalid",sessionCookie:"__Host-apgic_session=fixture"};
 let writes=0;
 const send:typeof fetch=async(url,init)=>{writes++;assert.equal(String(url),"https://ci.example.invalid/v1/specialist-feedback");assert.equal(new Headers(init?.headers).get("X-Feedback-Identity"),actor);return new Response(JSON.stringify({id,state:"PENDING"}),{status:201});};
 await readPersonalSessionJSON(session,"/v1/specialist-feedback",{method:"POST",headers:{"X-Feedback-Identity":actor},body:JSON.stringify({booking_id:booking,rating:4})},()=>true,send);
 await assert.rejects(readPersonalSessionJSON(session,"/v1/specialist-feedback?other=1",{method:"POST",body:"{}"},()=>true,send),/PERSONAL_REQUEST_INVALID/);
 await assert.rejects(readPersonalSessionJSON(session,"/v1/specialist-feedback",{method:"GET"},()=>true,send),/PERSONAL_REQUEST_INVALID/);
 assert.equal(writes,1);
});
