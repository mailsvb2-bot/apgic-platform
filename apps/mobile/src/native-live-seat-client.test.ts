import {test} from "node:test";
import assert from "node:assert/strict";
import {readNativeLiveSeat,nativeLiveSeatKey} from "./native-live-seat-client.ts";
import {liveSeatPath,requireLiveSeatReadback,liveSeatCanReserve,liveSeatCanCancel} from "../../../packages/contracts/src/live-event-seat.ts";
const actor="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002",event="00000000-0000-4000-8000-000000000003",holdID="00000000-0000-4000-8000-000000000004",product="00000000-0000-4000-8000-000000000005";
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic"};
const stamp="2026-12-25T13:00:00Z";
const profile={identity_id:actor,as_of:stamp,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const initial={identity_id:actor,event_id:event,hold:null};
const hold={id:holdID,event_id:event,product_id:product,price_minor:52000,currency:"RUB",state:"ACTIVE",expires_at:stamp,payment_available:false,payment_status:"NOT_STARTED",refund_status:"NONE"};
const active={...initial,hold};
const cancelled={...initial,hold:{...hold,state:"CANCELLED"}};
const reply=(value:unknown,status=200)=>status===204?new Response(null,{status}):new Response(JSON.stringify(value),{status});
test("native reserve and exact cancel use current signed owner, idempotency and canonical readback",async()=>{
 let actual:unknown=initial;
 const calls:string[]=[];
 const send:typeof fetch=async(url,init)=>{
  const path=new URL(String(url)).pathname,method=init?.method??"GET",headers=new Headers(init?.headers);
  assert.equal(headers.get("Cookie"),session.sessionCookie);
  assert.equal(init?.cache,"no-store");
  calls.push(method+" "+path);
  if(path==="/v1/client/personal")return reply(profile);
  assert.equal(path,liveSeatPath(event));assert.equal(headers.get("X-Live-Identity"),actor);
  if(method==="POST"){assert.ok(headers.get("Idempotency-Key"));assert.equal(init?.body,undefined);actual=active;return reply(hold,201)}
  if(method==="DELETE"){assert.equal(headers.get("X-Live-Hold"),holdID);actual=cancelled;return reply(null,204)}
  return reply(actual);
 };
 const empty=await readNativeLiveSeat(session,event,()=>true,undefined,send);
 const reserved=await readNativeLiveSeat(session,event,()=>true,{kind:"RESERVE",basis:empty,key:nativeLiveSeatKey(event)},send);
 assert.equal(reserved.hold?.state,"ACTIVE");
 const closed=await readNativeLiveSeat(session,event,()=>true,{kind:"CANCEL",basis:reserved},send);
 assert.equal(closed.hold?.state,"CANCELLED");
 assert.equal(calls.filter(x=>x.startsWith("POST")).length,1);assert.equal(calls.filter(x=>x.startsWith("DELETE")).length,1);
});
test("native never mutates a switched account or accepts a stale, foreign or payment-enabling response",async()=>{
 const basis=requireLiveSeatReadback(active,event,actor);
 let changedCalls=0;
 await assert.rejects(readNativeLiveSeat(session,event,()=>true,{kind:"CANCEL",basis},async()=>{changedCalls++;return reply({...profile,identity_id:other})}),/LIVE_SEAT_SESSION_CHANGED/);
 assert.equal(changedCalls,1);
 for(const bad of [{...active,identity_id:other},{...active,event_id:other},{...active,hold:{...hold,payment_available:true}},{...active,hold:{...hold,refund_status:"SUCCEEDED"}}])assert.throws(()=>requireLiveSeatReadback(bad,event,actor));
 let current=true;
 await assert.rejects(readNativeLiveSeat(session,event,()=>current,undefined,async(url)=>{if(String(url).endsWith("/personal"))return reply(profile);current=false;return reply(active)}),/LIVE_SEAT_SESSION_CHANGED/);
 const waiting=requireLiveSeatReadback({...active,hold:{...hold,state:"CANCELLED",payment_status:"AWAITING_CONFIRMATION"}},event,actor);
 assert.equal(liveSeatCanReserve(waiting.hold),false);
 assert.equal(liveSeatCanCancel(waiting.hold),false);
});

test("native seat verifies exact POST episode, recovers lost acknowledgement read-only, and never mutates changed basis",async()=>{
 const basis=requireLiveSeatReadback(initial,event,actor);
 for(const scenario of ["exact","wrong-receipt","missing-receipt","lost","changed-basis","stale-readback","session-loss"] as const){
  let posts=0,reads=0,actual:unknown=scenario==="changed-basis"?active:initial;
  const send:typeof fetch=async(url,init)=>{
   const path=new URL(String(url)).pathname;
   if(path==="/v1/client/personal")return reply(profile);
   if(init?.method==="POST"){
    posts++;
    if(scenario==="session-loss")return reply({},403);
    if(scenario!=="stale-readback")actual=active;
    if(scenario==="lost")throw Error("lost ACK");
    if(scenario==="missing-receipt")return reply({},201);
    if(scenario==="wrong-receipt")return reply({...hold,id:other},201);
    const {payment_status,refund_status,...receipt}=hold;
    return reply(receipt,201); // real Go POST omits payment/refund
   }
   reads++;return reply(actual);
  };
  const result=readNativeLiveSeat(session,event,()=>true,{kind:"RESERVE",basis,key:nativeLiveSeatKey(event)},send);
  if(scenario==="session-loss"){await assert.rejects(result,/LIVE_SEAT_SESSION_CHANGED/);assert.equal(reads,1);continue;}
  const value=await result;
  assert.equal(value.mutationConfirmed,scenario==="exact",scenario);
  assert.equal(posts,scenario==="changed-basis"?0:1,scenario);
  assert.equal(reads,scenario==="changed-basis"?1:2,scenario);
  assert.equal(value.hold?.id,scenario==="stale-readback"?undefined:holdID,scenario);
 }
});
test("native cancel exact hold readback cannot mistake a replacement or untouched hold for cancellation",async()=>{
 const basis=requireLiveSeatReadback(active,event,actor);
 for(const scenario of ["exact","lost","replacement","untouched","changed-basis"] as const){
  let deletes=0,actual:unknown=scenario==="changed-basis"?{...active,hold:{...hold,id:other}}:active;
  const send:typeof fetch=async(url,init)=>{
   if(String(url).endsWith("/personal"))return reply(profile);
   if(init?.method==="DELETE"){
    deletes++;assert.equal(new Headers(init.headers).get("X-Live-Hold"),holdID);
    if(scenario==="replacement")actual={...active,hold:{...hold,id:other}};
    else if(scenario!=="untouched")actual=cancelled;
    if(scenario==="lost")throw Error("lost ACK");
    return reply(null,204);
   }
   return reply(actual);
  };
  const output=await readNativeLiveSeat(session,event,()=>true,{kind:"CANCEL",basis},send);
  assert.equal(output.mutationConfirmed,scenario==="exact"||scenario==="lost",scenario);
  assert.equal(deletes,scenario==="changed-basis"?0:1);
 }
});

test("native reserve never writes when another device already owns a newer hold",async()=>{
 const basis=requireLiveSeatReadback(initial,event,actor);
 let writes=0;
 const actual=await readNativeLiveSeat(session,event,()=>true,{kind:"RESERVE",basis,key:nativeLiveSeatKey(event)},async(url,init)=>{
  if(String(url).endsWith("/personal"))return reply(profile);
  if(init?.method==="POST"){writes++;return reply(hold,201)}
  return reply(active);
 });
 assert.equal(actual.hold?.id,holdID);
 assert.equal(writes,0);
});
test("native cancel lost ACK independently recovers exact current cancellation without repeated write",async()=>{
 const basis=requireLiveSeatReadback(active,event,actor);
 let writes=0,actual:unknown=active;
 const result=await readNativeLiveSeat(session,event,()=>true,{kind:"CANCEL",basis},async(url,init)=>{
  if(String(url).endsWith("/personal"))return reply(profile);
  if(init?.method==="DELETE"){writes++;actual=cancelled;throw Error("lost ACK")}
  return reply(actual);
 });
 assert.equal(result.hold?.state,"CANCELLED");assert.equal(result.hold?.id,holdID);assert.equal(writes,1);
});
