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
