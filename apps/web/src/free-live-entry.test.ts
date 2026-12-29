import {test} from "node:test";
import assert from "node:assert/strict";
import {openWebFreeLiveEvent} from "./free-live-entry.ts";
const identity="00000000-0000-4000-8000-000000000001",registrationID="00000000-0000-4000-8000-000000000002",eventID="00000000-0000-4000-8000-000000000003";
const scope={identity,registrationID,eventID},time=new Date().toISOString();
const personal=(id=identity)=>({identity_id:id,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
const reg={id:registrationID,event_id:eventID,identity_id:identity,state:"REGISTERED",registered_at:time,event_state:"PUBLISHED"};
const grant={join_url:"https://join.invalid/room#ucr_join=local",expires_at:new Date(Date.now()+60_000).toISOString(),role:"attendee"};
function result(value:unknown,status=200){return new Response(JSON.stringify(value),{status,headers:{"Content-Type":"application/json"}});}
for(const mode of ["success","before-switch","after-switch","after-cancel","wrong-registration","paid","expired","hidden","duplicate-token","401","timeout"]){test("free event exact handoff: "+mode,async()=>{
 let active=true,ownerReads=0,regReads=0,joins=0,opens=0;
 const promise=openWebFreeLiveEvent(scope,()=>active,uri=>{assert.equal(uri,grant.join_url);opens++},async(url,init)=>{
  assert.equal(init?.credentials,"include");assert.equal(init?.cache,"no-store");assert.equal(init?.redirect,"error");
  if(url==="/v1/client/personal"){ownerReads++;return result(personal(mode==="before-switch"||mode==="after-switch"&&joins?registrationID:identity));}
  assert.equal(new Headers(init?.headers).get("X-Live-Identity"),identity);
  if(url===`/v1/live-events/${eventID}/registration`){regReads++;return result({...reg,...(mode==="after-cancel"&&regReads===2?{state:"CANCELLED"}:mode==="wrong-registration"?{id:eventID}:mode==="paid"?{payment_verified:true}:{})});}
  assert.equal(url,`/v1/live-events/${eventID}/join`);assert.equal(init?.method,"POST");joins++;
  if(mode==="hidden")active=false;if(mode==="timeout")return await new Promise<Response>(resolve=>setTimeout(()=>resolve(result(grant)),100));
  return result({...grant,...(mode==="expired"?{expires_at:new Date(Date.now()-1000).toISOString()}:mode==="duplicate-token"?{join_url:grant.join_url+"&ucr_join=second"}:{})},mode==="401"?401:200);
 },mode==="timeout"?10:8000);
 if(mode==="success"){assert.equal(await promise,true);assert.equal(opens,1);assert.equal(joins,1);assert.equal(regReads,2);assert.equal(ownerReads,4);}
 else {await assert.rejects(promise);assert.equal(opens,0);assert.equal(joins,["before-switch","wrong-registration","paid"].includes(mode)?0:1);}
})}

import {requireLiveEntryGrant} from "../../../packages/contracts/src/free-live-entry.ts";
test("host grant uses the same expiry and fragment boundary and cannot accept attendee role",()=>{
 const now=Date.now(),host={join_url:"https://join.invalid/room#ucr_join=local",expires_at:new Date(now+60_000).toISOString(),role:"host"};
 assert.equal(requireLiveEntryGrant(host,"host",now).join_url,host.join_url);
 assert.throws(()=>requireLiveEntryGrant({...host,role:"attendee"},"host",now));
 assert.throws(()=>requireLiveEntryGrant({...host,join_url:"https://join.invalid/room"},"host",now));
 assert.throws(()=>requireLiveEntryGrant({...host,expires_at:new Date(now+600_000).toISOString()},"host",now));
});
