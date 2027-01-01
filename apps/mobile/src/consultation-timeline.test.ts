import test from "node:test";
import assert from "node:assert/strict";
import {readConsultationTimeline} from "./consultation-journey-client.ts";
import {createConsultationViewAuthority} from "../../../packages/contracts/src/consultation-access.ts";
import {requireConsultationTimeline,consultationTimelineFactLabel,consultationTimelineRecoveryLabel,consultationTimelineMessage,consultationTimelineStateLabel} from "../../../packages/contracts/src/consultation-timeline.ts";

const booking="00000000-0000-0000-0000-000000000001";
const owner="00000000-0000-0000-0000-000000000002";
const start="2026-01-02T03:04:05Z",end="2026-01-02T03:05:05Z";
const timeline={booking_id:booking,booking_state:"COMPLETED",consultation_state:"COMPLETED",requires_followup:false,
 facts:[{fact_type:"RECOVERY_STARTED",role:"SYSTEM",evidence_ref:"proof-1",occurred_at:start},{fact_type:"ENDED",role:"SYSTEM",evidence_ref:"proof-2",occurred_at:end}],
 recovery:[{action:"FALLBACK_PROVIDER",reason_code:"COMM_RECOVERY_FALLBACK",decided_at:start}]};
test("shared timeline validates canonical scope, ordered evidence and recovery, does not render private evidence",()=>{
 const value=requireConsultationTimeline(timeline,booking);
 assert.equal(consultationTimelineFactLabel(value.facts[0]),"Восстановление связи");
 assert.equal(consultationTimelineRecoveryLabel(value.recovery[0]),"Резервный медиапровайдер — Переключение для восстановления связи");
 assert.equal(consultationTimelineMessage(value),"");
 assert.deepEqual(consultationTimelineStateLabel(value),{consultation:"Завершён",booking:"Завершена"});
 for(const reason_code of ["opaque private provider text","COMM_RECOVERY_EXHAUSTED_REFUND","__proto__"]){
  const unknown=requireConsultationTimeline({...timeline,recovery:[{...timeline.recovery[0],reason_code}]},booking);
  assert.equal(consultationTimelineRecoveryLabel(unknown.recovery[0]),"Резервный медиапровайдер");
 }
 assert.match(consultationTimelineMessage(requireConsultationTimeline({...timeline,booking_state:"CONFIRMED",consultation_state:"TECHNICAL_FAILURE",requires_followup:true},booking)),/технический сбой/i);
 for(const input of [{...timeline,booking_id:owner},{...timeline,requires_followup:true},{...timeline,consultation_state:"UNKNOWN"},
  {...timeline,facts:[timeline.facts[1],timeline.facts[0]]},{...timeline,facts:[{...timeline.facts[0],role:"INVALID"}]},
  {...timeline,facts:[{...timeline.facts[0],evidence_ref:""}]},{...timeline,recovery:[{...timeline.recovery[0],decided_at:"bad"}]},{...timeline,facts:[] ,recovery:null}]){
  assert.throws(()=>requireConsultationTimeline(input,booking),/CONSULT_TIMELINE_INVALID/);
 }
});
test("native reads canonical signed timeline without mutation, validates failure and wrong booking",async()=>{
 const config={baseURL:"https://apg.invalid",sessionCookie:"cookie=test",expectedIdentity:owner};
 const v=await readConsultationTimeline(config,booking,async(url,init)=>{
  assert.equal(url,"https://apg.invalid/v1/consultations/"+booking+"/timeline");
  assert.equal(init.method,"GET");assert.equal(init.cache,"no-store");assert.equal(init.credentials,"include");
  assert.equal(init.headers.Cookie,"cookie=test");assert.equal(init.headers["X-Consultation-Participant-Identity"],owner);assert.equal(init.body,undefined);
  return {status:200,json:async()=>timeline};
 });
 assert.equal(v.facts.length,2);
 for(const [status,code] of [[401,"CONSULT_SESSION_REQUIRED"],[403,"CONSULT_SESSION_REQUIRED"],[404,"CONSULT_NOT_FOUND"],[503,"CONSULT_UNAVAILABLE"]] as const){
  await assert.rejects(readConsultationTimeline(config,booking,async()=>({status,json:async()=>timeline})),new RegExp(code));
 }
 await assert.rejects(readConsultationTimeline(config,booking,async()=>({status:200,json:async()=>({...timeline,booking_id:owner})})),/CONSULT_TIMELINE_INVALID/);
});
test("stalled native history transport and response body both expire; a fresh read recovers",async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 const config={baseURL:"https://apg.invalid",sessionCookie:"cookie=test",expectedIdentity:owner};
 for(const bodyStall of [false,true]){
  let captured:AbortSignal|undefined,reads=0,bodyReads=0;
  let release:(value:any)=>void=()=>{};
  const stalled=new Promise<any>(resolve=>{release=resolve;});
  const old=readConsultationTimeline(config,booking,async(_url,init)=>{
   reads++;captured=init.signal;
   if(bodyStall)return {status:200,json:()=>{bodyReads++;return stalled;}};
   return stalled;
  });
  const denied=assert.rejects(old,/CONSULT_EVIDENCE_TIMEOUT/);
  await Promise.resolve();
  t.mock.timers.tick(8000);
  await denied;
  assert.equal(reads,1);assert.equal(captured?.aborted,true);
  assert.equal(bodyReads,bodyStall?1:0);
  const current=await readConsultationTimeline(config,booking,async()=>({status:200,json:async()=>timeline}));
  assert.equal(current.booking_id,booking);
  // A transport that ignores abort can still finish, but the timed-out
  // promise remains rejected and cannot replace the verified fresh read.
  release(bodyStall?timeline:{status:200,json:async()=>timeline});
  await Promise.resolve();
  await denied;
 }
});
test("late timeline from previous screen cannot be rendered after owner/background invalidation",async()=>{
 const authority=createConsultationViewAuthority();const old=authority.capture();
 const promise=Promise.resolve(requireConsultationTimeline(timeline,booking));
 authority.invalidate();
 await promise; assert.equal(old(),false);assert.equal(authority.capture()(),true);
});
