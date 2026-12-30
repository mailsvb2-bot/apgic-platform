import assert from "node:assert/strict";
import test from "node:test";
import {validEntries,validHold} from "../../../packages/contracts/src/client-waitlist.ts";
test("waitlist contract refuses malformed candidate and unconfirmed hold",()=>{
  assert.equal(validEntries({entries:[]}),true);
  assert.equal(validEntries({entries:[{request:{id:"w",mode:"EARLIER",before:"2030-01-01"},candidates:[{slot:{id:"s",starts_at:"2030-01-01"},price_minor:0,currency:"RUB",display_name:"Test"}]}]}),false);
  assert.equal(validHold({id:"h",booking_id:"b",booking_state:"FAILED",expires_at:"2030-01-01"}),false);
});

import {confirmSpecificWaitlistHold,readSpecificWaitlistHold,specificWaitlistPreference,confirmedSpecificWaitlistPreference,waitlistStatus,waitlistNoticeText} from "../../../packages/contracts/src/client-waitlist.ts";
const waitID="specific-wait";
const slotID="selected-slot";
const hold={id:"owned-hold",booking_id:"owned-booking",slot_id:slotID,booking_state:"HELD",expires_at:new Date(Date.now()+600000).toISOString()};
const request={id:waitID,mode:"SPECIFIC" as const,before:new Date(Date.now()+86400000).toISOString()};
const entry={request,status:"RESERVED" as const,specialist_name:"Verified specialist",candidates:[],hold};

test("specific preference validates exact selected professional and requested deadline",()=>{
 const value=specificWaitlistPreference("intent","specialist",30,Date.UTC(2030,0,1));
 assert.equal(value.before,"2030-01-31T00:00:00.000Z");
 assert.equal(confirmedSpecificWaitlistPreference({...value,id:"wait"},value),true);
 assert.equal(confirmedSpecificWaitlistPreference({...value,id:"wait",before:"2030-02-01T00:00:00.000Z"},value),false);
 assert.equal(confirmedSpecificWaitlistPreference({...value,id:"wait",specialist_id:"foreign"},value),false);
});

test("specific acceptance proves signed durable exact selected reservation before checkout",async()=>{
 const paths:string[]=[];
 const result=await confirmSpecificWaitlistHold(async(path,method,body)=>{
  paths.push(path);
  if(method==="POST"){assert.deepEqual(body,{slot_id:slotID});return hold;}
  return {entries:[entry]};
 },waitID,slotID,()=>true);
 assert.equal(result.hold.id,hold.id);
 assert.deepEqual(paths,["/v1/client/waitlist/specific-wait/accept","/v1/client/waitlist"]);
 const advanced={...entry,hold:{...hold,booking_state:"CONFIRMED"}};
 assert.equal((await readSpecificWaitlistHold(async()=>({entries:[advanced]}),waitID,hold,()=>true)).hold.booking_state,"CONFIRMED");
});

test("ambiguous/stale/mismatched acceptance cannot start checkout or automatically repeat POST",async()=>{
 for(const bad of [
  {...entry,request:{...request,id:"other"}},
  {...entry,hold:{...hold,booking_id:"other"}},
  {...entry,hold:{...hold,slot_id:"other"}},
  {...entry,hold:{...hold,id:"other"}},
  {...entry,hold:{...hold,expires_at:"2000-01-01"}},
 ]){
  let posts=0;
  await assert.rejects(confirmSpecificWaitlistHold(async(_,method)=>{
   if(method==="POST"){posts++;return hold;}
   return {entries:[bad]};
  },waitID,slotID,()=>true),/WAITLIST_READBACK_INVALID/);
  assert.equal(posts,1);
 }
 let reads=0;
 await assert.rejects(confirmSpecificWaitlistHold(async(_,method)=>{
  if(method==="POST")return {...hold,slot_id:"wrong"};
  reads++;return {entries:[entry]};
 },waitID,slotID,()=>true),/WAITLIST_RECEIPT_INVALID/);
 assert.equal(reads,0);
 let posts=0;
 await assert.rejects(confirmSpecificWaitlistHold(async()=>{posts++;throw new Error("lost reply");},waitID,slotID,()=>true),/lost reply/);
 assert.equal(posts,1);
 let current=true;
 await assert.rejects(confirmSpecificWaitlistHold(async()=>{current=false;return hold;},waitID,slotID,()=>current),/WAITLIST_CONTEXT_CHANGED/);
});

test("lost signed acceptance acknowledgement recovers only exact owned current hold without another POST",async()=>{
 const owner="123e4567-e89b-42d3-a456-426614174000";
 const recovered={...entry,hold:{...hold,client_identity_id:owner}};
 const calls:string[]=[];
 const verified=await confirmSpecificWaitlistHold(async(path,method,body)=>{
  calls.push(path);
  if(method==="POST"){assert.deepEqual(body,{slot_id:slotID});throw new Error("lost reply after commit");}
  return {identity_id:owner,entries:[recovered]};
 },waitID,slotID,()=>true,owner);
 assert.equal(verified.hold.id,hold.id);
 assert.deepEqual(calls,["/v1/client/waitlist/specific-wait/accept","/v1/client/waitlist"]);
 // The owner projection must explicitly identify the reserved episode and
 // hold's actual owner; no unbound legacy or expired hold is enough.
 for(const bad of [
  {identity_id:"foreign",entries:[recovered]},
  {identity_id:owner,entries:[]},
  {identity_id:owner,entries:[{...recovered,request:{...request,id:"other"}}]},
  {identity_id:owner,entries:[{...recovered,request:{...request,mode:"EARLIER"}}]},
  {identity_id:owner,entries:[{...recovered,status:undefined}]},
  {identity_id:owner,entries:[{...recovered,hold:{...hold}}]},
  {identity_id:owner,entries:[{...recovered,hold:{...recovered.hold,client_identity_id:"foreign"}}]},
  {identity_id:owner,entries:[{...recovered,hold:{...recovered.hold,slot_id:"other"}}]},
  {identity_id:owner,entries:[{...recovered,hold:{...recovered.hold,expires_at:"2000-01-01"}}]},
  {identity_id:owner,entries:[recovered,recovered]},
 ]){
  let posts=0,reads=0;
  await assert.rejects(confirmSpecificWaitlistHold(async(_,method)=>{
   if(method==="POST"){posts++;throw Object.assign(Error("upstream unavailable"),{status:503});}
   reads++;return bad;
  },waitID,slotID,()=>true,owner),/WAITLIST_READBACK_INVALID/);
  assert.equal(posts,1);assert.equal(reads,1);
 }
 for(const status of [400,401,403,404,409]){
  let reads=0;
  await assert.rejects(confirmSpecificWaitlistHold(async(_,method)=>{
   if(method==="POST")throw Object.assign(Error("definite rejection"),{status});reads++;return {};
  },waitID,slotID,()=>true,owner),/definite rejection/);
  assert.equal(reads,0);
 }
 let current=true,reads=0;
 await assert.rejects(confirmSpecificWaitlistHold(async(_,method)=>{
  if(method==="POST")throw Error("lost reply");reads++;current=false;return {identity_id:owner,entries:[recovered]};
 },waitID,slotID,()=>current,owner),/WAITLIST_CONTEXT_CHANGED/);
 assert.equal(reads,1);
});

test("waitlist terminal/unavailable states do not present selectable offers",()=>{
 assert.equal(waitlistStatus({...entry,hold:undefined,status:"UNAVAILABLE"}),"UNAVAILABLE");
 assert.equal(waitlistStatus({...entry,hold:undefined,status:"WAITING",request:{...request,before:"2000-01-01"}}),"EXPIRED");
 assert.equal(validEntries({entries:[{...entry,status:"AVAILABLE"}]}),false);
 assert.equal(validEntries({entries:[entry,entry]}),false);
});

test("owner and exact waitlist episode are verified, scheduling never asserts delivery",()=>{
 const actor="123e4567-e89b-42d3-a456-426614174000",episode="2030-01-01T12:00:00Z";
 const base={...entry,status:"WAITING" as const,hold:undefined,request:{...request,availability_notified_at:episode}};
 assert.equal(validEntries({identity_id:actor,entries:[base]},actor),true);
 assert.equal(waitlistNoticeText(base),null);
 const sent={...base,request:{...base.request,availability_notice:{notice_id:"123e4567-e89b-42d3-a456-426614174010",episode_at:episode,state:"SENT" as const}}};
 assert.equal(validEntries({identity_id:actor,entries:[sent]},actor),true);
 assert.match(waitlistNoticeText(sent)??"",/доставка не подтверждена/);
 assert.equal(validEntries({identity_id:"foreign",entries:[sent]},actor),false);
 assert.equal(validEntries({identity_id:actor,entries:[{...sent,request:{...sent.request,availability_notified_at:"2030-01-01T13:00:00Z"}}]},actor),false);
 assert.equal(validEntries({identity_id:actor,entries:[{...sent,request:{...sent.request,availability_notice:{...sent.request.availability_notice,endpoint_ref:"private"}}}]},actor),false);
});

import {saveWaitlistPreference,withdrawWaitlistPreference,earlierWaitlistPreference} from "../../../packages/contracts/src/client-waitlist.ts";
const preferenceIdentity="123e4567-e89b-42d3-a456-426614174000";
const preference=specificWaitlistPreference("intent","specialist",14,Date.UTC(2030,0,1));
const preferenceEntry={request:{...preference,id:"saved"},status:"WAITING" as const,candidates:[]};
test("preference current signed readback recovers lost acknowledgement once without resetting the deadline",async()=>{
 const writes:unknown[]=[];
 const response={identity_id:preferenceIdentity,entries:[preferenceEntry]};
 const send=async(path:string,method?:string,body?:unknown)=>{
  assert.equal(path,"/v1/client/waitlist");
  if(method==="POST"){writes.push(body);throw new Error("transport lost after commit");}
  return response;
 };
 assert.equal((await saveWaitlistPreference(send,preference,()=>true,preferenceIdentity)).entry.request.id,"saved");
 assert.equal((await saveWaitlistPreference(send,preference,()=>true,preferenceIdentity,false)).entry.request.before,preference.before);
 assert.deepEqual(writes,[preference]);
});
test("preference rejects missing, stale, duplicate, foreign, mismatched and revoked readbacks",async()=>{
 for(const bad of [
  {identity_id:preferenceIdentity,entries:[]},
  {identity_id:preferenceIdentity,entries:[{...preferenceEntry,request:{...preferenceEntry.request,before:"2030-01-16T00:00:00Z"}}]},
  {identity_id:preferenceIdentity,entries:[{...preferenceEntry,request:{...preferenceEntry.request,id:"other"}}]},
  {identity_id:preferenceIdentity,entries:[preferenceEntry,{...preferenceEntry,request:{...preferenceEntry.request,id:"duplicate"}}]},
  {identity_id:"foreign",entries:[preferenceEntry]},
 ]){
  let posts=0;
  await assert.rejects(saveWaitlistPreference(async(_,method)=>{if(method==="POST"){posts++;return preferenceEntry.request;}return bad;},preference,()=>true,preferenceIdentity));
  assert.equal(posts,1);
 }
 let reads=0;
 await assert.rejects(saveWaitlistPreference(async(_,method)=>{if(method==="POST")throw Object.assign(new Error("denied"),{status:403});reads++;return {};},preference,()=>true,preferenceIdentity));
 assert.equal(reads,0);
 let current=true;
 await assert.rejects(saveWaitlistPreference(async()=>{current=false;return preferenceEntry.request;},preference,()=>current,preferenceIdentity),/WAITLIST_CONTEXT_CHANGED/);
});
test("earlier preference proves exact original booking instant and rejects transferred or changed booking",async()=>{
 const earlier=earlierWaitlistPreference("booking","2030-01-20T08:30:00+03:00");
 const saved={...earlier,id:"earlier",before:"2030-01-20T05:30:00Z"};
 const response={identity_id:preferenceIdentity,entries:[{request:saved,status:"WAITING",candidates:[]}]};
 assert.equal((await saveWaitlistPreference(async(_,method)=>method==="POST"?saved:response,earlier,()=>true,preferenceIdentity)).entry.request.before,"2030-01-20T05:30:00Z");
 for(const bad of [{...saved,booking_id:"other"},{...saved,rescheduled:true},{...saved,before:"2030-01-21T05:30:00Z"},{...saved,before:"2030-01-20T05:30:00.000001Z"}]){
  await assert.rejects(saveWaitlistPreference(async()=>({identity_id:preferenceIdentity,entries:[{request:bad,status:"WAITING",candidates:[]}]}),earlier,()=>true,preferenceIdentity,false));
 }
});
test("withdrawal verifies signed absence after lost DELETE, never removes booking or falsely succeeds",async()=>{
 let deletes=0;
 const send=async(_:string,method?:string)=>{if(method==="DELETE"){deletes++;throw new Error("lost ACK");}return {identity_id:preferenceIdentity,entries:[]};};
 assert.deepEqual(await withdrawWaitlistPreference(send,"saved",()=>true,preferenceIdentity),[]);
 assert.equal(deletes,1);
 await assert.rejects(withdrawWaitlistPreference(async(_,method)=>method==="DELETE"?null:{identity_id:preferenceIdentity,entries:[preferenceEntry]},"saved",()=>true,preferenceIdentity),/WAITLIST_WITHDRAWAL_UNCONFIRMED/);
 await assert.rejects(withdrawWaitlistPreference(async(_,method)=>method==="DELETE"?null:{identity_id:"foreign",entries:[]},"saved",()=>true,preferenceIdentity),/WAITLIST_READBACK_INVALID/);
});
