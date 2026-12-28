import assert from "node:assert/strict";
import test from "node:test";
import {parseClientPersonalView,requireUpcomingPage,mergeUpcomingPage,personalBookingScope,personalConsultationMayOpen} from "../../../packages/contracts/src/client-personal.ts";
import {readPersonalUpcomingPage,readPersonalUpcomingFirstPageSelection,resolvePersonalUpcomingFocus} from "./client-personal-session.ts";
const owner="10000000-0000-0000-0000-000000000001";
const id=(n:number)=>"20000000-0000-0000-0000-"+String(n).padStart(12,"0");
const asOf="2026-12-26T00:00:00Z";
const row=(n:number)=>({booking_id:id(n),state:"CONFIRMED" as const,consultation_state:"READY" as const,starts_at:"2027-01-03T10:00:00.123456Z",ends_at:"2027-01-03T11:00:00Z",specialist_name:"Specialist "+n,specialist_profession:"PSYCHOLOGIST"});
const view=parseClientPersonalView({identity_id:owner,as_of:asOf,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:Array.from({length:30},(_,i)=>row(i+1)),history:[],requests:[],next_upcoming_cursor:"exact-anchor"});
const response=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status,headers:{"content-type":"application/json"}});
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
test("upcoming pages append the later consultation, preserve original links and stable tied timestamps",async()=>{
 const send=(async(url,init)=>{
  assert.equal(String(url),session.baseURL+"/v1/client/personal/upcoming/confirmed-owner?after=exact-anchor");
  assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),owner);
  return response({identity_id:owner,as_of:asOf,items:[row(31),row(32)]});
 }) as typeof fetch;
 const page=await readPersonalUpcomingPage(session,owner,view.next_upcoming_cursor!,()=>true,send);
 const merged=mergeUpcomingPage(view,page);
 assert.equal(merged.upcoming.length,32);assert.equal(merged.upcoming[30].booking_id,id(31));assert.equal(merged.next_upcoming_cursor,undefined);
 assert.equal(merged.preferences,view.preferences);assert.equal(merged.history,view.history);
 assert.equal(personalBookingScope(view,owner,id(31)),"NEEDS_EXACT");
 assert.throws(()=>requireUpcomingPage({...page,items:[row(32),row(31)]},owner));
 assert.throws(()=>requireUpcomingPage({...page,items:[row(31),row(31)]},owner));
 assert.throws(()=>requireUpcomingPage({...page,items:[{...row(31),state:"CANCELLED"}]},owner));
});
test("legacy first-page refresh replaces stale rows and preserves unrelated cabinet state",async()=>{
 const historical={...row(50),state:"COMPLETED" as const,consultation_state:"COMPLETED" as const};
 const legacy={...view,next_upcoming_cursor:undefined,history:[historical]};
 const fresh=requireUpcomingPage({identity_id:owner,as_of:asOf,items:[row(31)]},owner);
 const merged=mergeUpcomingPage(legacy,fresh,"");
 assert.deepEqual(merged.upcoming.map(x=>x.booking_id),[id(31)]);
 assert.equal(merged.history,legacy.history);assert.equal(merged.preferences,legacy.preferences);
 assert.equal(merged.requests,legacy.requests);assert.equal(merged.next_upcoming_cursor,undefined);
 let calls=0;
 const send=(async(url,init)=>{
  calls++;assert.equal(String(url),session.baseURL+"/v1/client/personal/upcoming/"+id(30)+"/confirmed-owner");
  assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),owner);
  return response({identity_id:owner,as_of:asOf,item:row(30)});
 }) as typeof fetch;
 assert.equal(await readPersonalUpcomingFirstPageSelection(session,legacy,fresh,id(50),()=>true,send),null);
 assert.equal(calls,0);
 const selected=await readPersonalUpcomingFirstPageSelection(session,legacy,fresh,id(30),()=>true,send);
 assert.equal(selected?.bookingID,id(30));assert.equal(selected?.item?.booking_id,id(30));assert.equal(calls,1);
 const missing=await readPersonalUpcomingFirstPageSelection(session,legacy,fresh,id(30),()=>true,(async()=>response({identity_id:owner,as_of:asOf,item:null})) as typeof fetch);
 assert.deepEqual(missing,{bookingID:id(30),item:null});
});
test("native later focus reads exact consultation once, never falsely reports old node as removed",async()=>{
 let count=0;
 const send=(async(url,init)=>{
  count++;assert.equal(String(url),session.baseURL+"/v1/client/personal/upcoming/"+id(31)+"/confirmed-owner");
  assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),owner);
  return response({identity_id:owner,as_of:asOf,item:row(31)});
 }) as typeof fetch;
 const exact=await resolvePersonalUpcomingFocus(session,view,id(31),()=>true,send);
 assert.equal(count,1);assert.equal(exact.item?.booking_id,id(31));assert.ok(personalConsultationMayOpen(exact.item!,false));
 assert.equal(exact.view.upcoming.length,31);assert.equal(exact.view.next_upcoming_cursor,view.next_upcoming_cursor);
 await assert.rejects(resolvePersonalUpcomingFocus(session,view,id(31),()=>true,(async()=>response({},404)) as typeof fetch),/UNAVAILABLE/);
 await assert.rejects(resolvePersonalUpcomingFocus(session,view,id(31),()=>true,(async()=>response({identity_id:id(1),as_of:asOf,item:row(31)})) as typeof fetch));
 const missing=await resolvePersonalUpcomingFocus(session,view,id(31),()=>true,(async()=>response({identity_id:owner,as_of:asOf,item:null})) as typeof fetch);
 assert.equal(missing.item,null);assert.equal(missing.view,view);
});
