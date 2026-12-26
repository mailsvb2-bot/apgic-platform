import {test} from "node:test";
import assert from "node:assert/strict";
import {hasLiveMediaTicket,type LiveAccessEligibility,type LiveEvent} from "../../../packages/contracts/src/r9-live-events.ts";
test("R9 mobile never confuses eligible participant with room credentials",()=>{
 const access:LiveAccessEligibility={allowed:true,reason_code:"LIVE_JOIN_ELIGIBLE",provider_ready:true};
 assert.equal(hasLiveMediaTicket(access),false);
});
test("R9 client holds one server-owned event model",()=>{
 const x:LiveEvent={id:"e",organization_id:"o",title:"Тестовая встреча",description:"",
  format:"GROUP",starts_at:"2026-11-01T11:00:00Z",ends_at:"2026-11-01T12:00:00Z",
  capacity:12,registered:3,state:"PUBLISHED",price_minor:0,currency:"RUB",recording_available:false};
 assert.equal(x.registered,3);
 assert.equal(x.recording_available,false);
});

test("same catalog/history native handoff never opens on stale registration, paid state, malformed or expired provider capability",async()=>{
 const {openNativeFreeEvent}=await import("./native-live-registration-client.ts");
 const {readFileSync}=await import("node:fs");
 const source=readFileSync(new URL("./r9-live-events.tsx",import.meta.url),"utf8");
 // The catalog must call the tested owner, never the deliberately closed eligibility route.
 assert.match(source,/await openNativeFreeEvent\(/);assert.doesNotMatch(source,/\/access`/);
 const id="87654321-1234-1234-1234-123456789012",owner="87654321-1234-1234-1234-123456789013",event="87654321-1234-1234-1234-123456789014";
 const {requireFreeLiveEntryGrant,requireFreeLiveEntryRegistration}=await import("../../../packages/contracts/src/free-live-entry.ts");
 const reg={id,event_id:event,identity_id:owner,state:"REGISTERED" as const,event_state:"PUBLISHED" as const,registered_at:new Date().toISOString()};
 const scope={eventID:event,registrationID:id,identity:owner};requireFreeLiveEntryRegistration(scope,reg);
 for(const row of [{...reg,payment_verified:true},{...reg,state:"CANCELLED" as const},{...reg,event_state:"COMPLETED" as const},{...reg,identity_id:id}])assert.throws(()=>requireFreeLiveEntryRegistration(scope,row));
 const valid={join_url:"https://join.invalid/room#ucr_join=local",expires_at:new Date(Date.now()+60_000).toISOString(),role:"attendee"};
 assert.equal(requireFreeLiveEntryGrant(valid).join_url,valid.join_url);
 for(const row of [{...valid,expires_at:new Date(Date.now()-1000).toISOString()},{...valid,expires_at:new Date(Date.now()+600_000).toISOString()},{...valid,join_url:"https://join.invalid/room#ucr_join=x&ucr_join=y"},{...valid,role:"host"}])assert.throws(()=>requireFreeLiveEntryGrant(row));
 let calls=0;await assert.rejects(openNativeFreeEvent({baseURL:"https://api.invalid"},event,id,owner,()=>false,async()=>{calls++},async()=>{calls++;throw Error("unexpected network")}));assert.equal(calls,0);
});
