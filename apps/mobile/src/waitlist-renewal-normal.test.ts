import assert from "node:assert/strict";
import test from "node:test";
import {canRenewExpiredSpecificWaitlist,renewExpiredSpecificWaitlist,specificWaitlistMinutes,specificWaitlistPreference,validSpecificWaitlistDuration,waitlistStatus,type Entry} from "../../../packages/contracts/src/client-waitlist.ts";

test("ordinary expired preference renewal reuses the exact saved specialist and request for each offered duration",async()=>{
 const now=Date.UTC(2030,0,1);
 const expired:Entry={request:{id:"saved",mode:"SPECIFIC",help_intent_id:"intent",specialist_id:"specialist",before:new Date(now-86400000).toISOString()},specialist_name:"Synthetic specialist",status:"EXPIRED",candidates:[]};
 for(const duration of [{days:"0",hours:"2",minutes:"37"},{days:"3",hours:"4",minutes:"15"},{days:"42",hours:"0",minutes:"0"}]){
  const paths:string[]=[];
  const request={...expired.request,before:new Date(now+specificWaitlistMinutes(duration)*60000).toISOString()};
  const renewed:Entry={...expired,request,status:"WAITING"};
  assert.ok(canRenewExpiredSpecificWaitlist(expired,now));
  const result=await renewExpiredSpecificWaitlist(async(path,method="GET",body)=>{
   paths.push(method+" "+path);
   if(method==="POST"){assert.deepEqual(body,{mode:"SPECIFIC",help_intent_id:"intent",specialist_id:"specialist",before:request.before});return request;}
   return {identity_id:"owner",entries:[renewed]};
  },expired,duration,()=>true,"owner",now);
  assert.deepEqual(result.entry,renewed);
  assert.equal(waitlistStatus(result.entry,now),"WAITING");
  assert.equal(canRenewExpiredSpecificWaitlist(result.entry,now),false);
  assert.deepEqual(paths,["POST /v1/client/waitlist","GET /v1/client/waitlist"]);
 }
});


test("arbitrary positive minute durations keep the canonical ninety-day waitlist deadline",()=>{
 const now=Date.UTC(2030,0,1);
 assert.equal(specificWaitlistPreference("intent","specialist",{days:"0",hours:"5",minutes:"11"},now).before,"2030-01-01T05:11:00.000Z");
 assert.equal(specificWaitlistPreference("intent","specialist",{days:"42",hours:"2",minutes:"3"},now).before,new Date(now+(42*1440+123)*60000).toISOString());
 assert.equal(specificWaitlistMinutes({days:"90",hours:"0",minutes:"0"}),90*1440);
 for(const invalid of [{days:"0",hours:"0",minutes:"0"},{days:"90",hours:"0",minutes:"1"},{days:"-1",hours:"2",minutes:"0"},{days:"0.5",hours:"0",minutes:"0"},{days:"",hours:"2",minutes:"0"}]){
  assert.equal(validSpecificWaitlistDuration(invalid),false);
  assert.throws(()=>specificWaitlistPreference("intent","specialist",invalid,now),/WAITLIST_INVALID/);
 }
});
