import assert from "node:assert/strict";
import test from "node:test";
import {canRenewExpiredSpecificWaitlist,renewExpiredSpecificWaitlist,specificWaitlistDays,waitlistStatus,type Entry} from "../../../packages/contracts/src/client-waitlist.ts";

test("ordinary expired preference renewal reuses the exact saved specialist and request for each offered duration",async()=>{
 const now=Date.UTC(2030,0,1);
 const expired:Entry={request:{id:"saved",mode:"SPECIFIC",help_intent_id:"intent",specialist_id:"specialist",before:new Date(now-86400000).toISOString()},specialist_name:"Synthetic specialist",status:"EXPIRED",candidates:[]};
 for(const days of specificWaitlistDays){
  const paths:string[]=[];
  const request={...expired.request,before:new Date(now+days*86400000).toISOString()};
  const renewed:Entry={...expired,request,status:"WAITING"};
  assert.ok(canRenewExpiredSpecificWaitlist(expired,now));
  const result=await renewExpiredSpecificWaitlist(async(path,method="GET",body)=>{
   paths.push(method+" "+path);
   if(method==="POST"){assert.deepEqual(body,{mode:"SPECIFIC",help_intent_id:"intent",specialist_id:"specialist",before:request.before});return request;}
   return {identity_id:"owner",entries:[renewed]};
  },expired,days,()=>true,"owner",now);
  assert.deepEqual(result.entry,renewed);
  assert.equal(waitlistStatus(result.entry,now),"WAITING");
  assert.equal(canRenewExpiredSpecificWaitlist(result.entry,now),false);
  assert.deepEqual(paths,["POST /v1/client/waitlist","GET /v1/client/waitlist"]);
 }
});
