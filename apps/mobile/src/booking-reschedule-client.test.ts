import {test} from "node:test";
import assert from "node:assert/strict";
import {decideReschedule,proposeReschedule,readReschedules,rescheduleKey} from "./booking-reschedule-client.ts";
import {localMinuteToISO,parseRescheduleSnapshot,rescheduleAppointmentChanged,relativeRescheduleDraft,relativeDraftMatches,absoluteRescheduleDraft,rescheduleAnchorMatches} from "../../../packages/contracts/src/booking-reschedule-request.ts";
const booking="123e4567-e89b-42d3-a456-426614174001",id="123e4567-e89b-42d3-a456-426614174002";
const start="2027-01-02T09:37:00.000Z";
const row={id,booking_id:booking,proposed_start:start,original_start:"2027-01-02T09:36:00Z",original_end:"2027-01-02T10:36:00Z",created_at:"2026-12-23T12:00:00Z",mine:false,state:"PENDING" as const};
const session={baseURL:"http://127.0.0.1:8080",sessionCookie:"test-cookie"};
const response=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status,headers:{"Content-Type":"application/json"}});
test("the minute-precise proposal uses the server key and the signed session",async()=>{
 const calls:string[]=[],draft={proposed_start:start,expected_original_start:row.original_start,expected_original_end:row.original_end};
 const send:typeof fetch=async(url,init)=>{calls.push(String(url));assert.equal(new Headers(init?.headers).get("Cookie"),"test-cookie");
  if(String(url).endsWith("/key"))return response({request_key:id});
  assert.equal(new Headers(init?.headers).get("Idempotency-Key"),id);
  assert.deepEqual(JSON.parse(String(init?.body)),draft);return response({...row,mine:true},201);};
 const key=await rescheduleKey(session,booking,()=>true,send);
 assert.equal((await proposeReschedule(session,booking,key,draft,()=>true,send)).state,"PENDING");
 assert.equal(calls.length,2);
});
test("acceptance is only reported for same proposal, same booking and exact time; reject own and stale",async()=>{
 const accepted=await decideReschedule(session,booking,row,"ACCEPTED",()=>true,async()=>response({...row,state:"ACCEPTED"}));
 assert.equal(accepted.state,"ACCEPTED");
 for(const falseProof of [
  {...row,proposed_start:"2027-01-03T09:37:00Z"},
  {...row,proposed_start:"2027-01-02T09:37:00.000001Z"},
  {...row,original_start:"2027-01-02T09:36:00.000001Z"},
  {...row,original_end:"2027-01-02T10:36:00.000001Z"},
  {...row,created_at:"2026-12-23T12:00:00.000001Z"},
  {...row,mine:true},
 ])await assert.rejects(decideReschedule(session,booking,row,"ACCEPTED",()=>true,async()=>response({...falseProof,state:"ACCEPTED"})),/UNCONFIRMED/);
 await assert.rejects(decideReschedule(session,booking,{...row,mine:true},"ACCEPTED",()=>true,async()=>{throw Error("must not send");}),/INVALID/);
 let current=true;
 await assert.rejects(readReschedules(session,booking,()=>current,async()=>{current=false;return response({requests:[row]});}),/CONTEXT_CHANGED/);
 await assert.rejects(readReschedules({...session,baseURL:"https://not-apgic.example"},booking,()=>true,async()=>{throw Error("must not send");}),/ORIGIN_INVALID/);
});
test("invalid calendar minutes cannot silently roll into another day",()=>{
 assert.ok(Number.isFinite(Date.parse(localMinuteToISO("2027-01-02T09:37"))));
 assert.throws(()=>localMinuteToISO("2027-02-30T09:37"));assert.throws(()=>localMinuteToISO("2027-01-02T09:37:05"));
});

test("current booking evidence wins over accepted historical proposals",async()=>{
 const bookingView={booking_id:booking,state:"CONFIRMED",starts_at:"2027-01-03T09:37:00Z",ends_at:"2027-01-03T10:37:00Z"};
 const historical={...row,state:"ACCEPTED"};
 const result=await readReschedules(session,booking,()=>true,async()=>response({booking:bookingView,requests:[historical]}));
 assert.equal(result.booking.starts_at,bookingView.starts_at);
 assert.equal(rescheduleAppointmentChanged(result,row.original_start,row.original_end),true);
 assert.equal(rescheduleAppointmentChanged(result,bookingView.starts_at,bookingView.ends_at),false);
 assert.throws(()=>parseRescheduleSnapshot({requests:[historical]},booking),/текущее время/);
 assert.throws(()=>parseRescheduleSnapshot({booking:{...bookingView,booking_id:id},requests:[]},booking),/текущее время/);
 assert.throws(()=>parseRescheduleSnapshot({booking:bookingView,requests:[row]},booking),/не согласованы/);
 assert.equal(rescheduleAppointmentChanged(parseRescheduleSnapshot({booking:{...bookingView,state:"CANCELLED"},requests:[]},booking),bookingView.starts_at,bookingView.ends_at),true);
 await assert.rejects(readReschedules(session,booking,()=>true,async()=>response({},404)),/BOOKING_UNAVAILABLE/);
});


test("relative shift uses elapsed days, hours and minutes in both directions and binds the exact receipt",async()=>{
 const start=new Date(Date.now()+20*86400000); start.setUTCSeconds(0,0);
 const source={booking_id:booking,state:"CONFIRMED" as const,starts_at:start.toISOString(),ends_at:new Date(start.getTime()+3600000).toISOString()};
 for(const direction of ["earlier","later"] as const){
  const draft=relativeRescheduleDraft(source,direction,"3","7","21");
  assert.equal(Date.parse(draft.proposed_start)-start.getTime(),(direction==="earlier"?-1:1)*(3*1440+7*60+21)*60000);
  assert.equal(relativeDraftMatches(draft,source),true);
  assert.equal(relativeDraftMatches(draft,{...source,starts_at:new Date(start.getTime()+60000).toISOString()}),false);
  const receipt={...row,mine:true,original_start:source.starts_at,original_end:source.ends_at,proposed_start:draft.proposed_start};
  assert.equal((await proposeReschedule(session,booking,id,draft,()=>true,async(_,init)=>{assert.deepEqual(JSON.parse(String(init?.body)),draft);return response(receipt,201);})).state,"PENDING");
  await assert.rejects(proposeReschedule(session,booking,id,draft,()=>true,async(_,init)=>init?.method==="POST"?response({...receipt,original_start:new Date(start.getTime()+60000).toISOString()},201):response({booking:source,requests:[]})),/пока не подтверждено/);
  let calls=0;await assert.rejects(proposeReschedule(session,booking,id,draft,()=>true,async()=>{calls++;return response({},400);}));assert.equal(calls,1);
 }
 for(const parts of [["0","0","0"],["-1","0","0"],["0","1.5","0"],["99999999999999999999","0","0"]])assert.throws(()=>relativeRescheduleDraft(source,"later",parts[0],parts[1],parts[2]));
 assert.throws(()=>relativeRescheduleDraft(source,"earlier","21","0","0"));
});

test("absolute draft is tied to the appointment at first edit; exact microsecond mismatch cannot be acknowledged",async()=>{
 const source={booking_id:booking,state:"CONFIRMED" as const,starts_at:"2035-01-02T09:36:00.123456Z",ends_at:"2035-01-02T10:36:00.123456Z"};
 const newMinute=new Date(Date.now()+20*86400000);newMinute.setSeconds(0,0);
 const local=new Date(newMinute.getTime()-newMinute.getTimezoneOffset()*60000).toISOString().slice(0,16);
 const draft=absoluteRescheduleDraft(source,local);
 assert.equal(draft.proposed_start,newMinute.toISOString());
 assert.equal(draft.expected_original_start,source.starts_at);
 assert.equal(draft.expected_original_end,source.ends_at);
 const newer={...source,starts_at:"2035-01-02T09:36:00.123457Z"};
 assert.equal(rescheduleAnchorMatches(source,source),true);
 assert.equal(rescheduleAnchorMatches(source,newer),false);
 assert.equal(relativeDraftMatches(draft,newer),false);
 assert.equal(rescheduleAnchorMatches(source,{...source,booking_id:id}),false);
 assert.equal(rescheduleAnchorMatches(source,{...source,state:"CANCELLED"}),false);
 assert.throws(()=>absoluteRescheduleDraft({...source,state:"CANCELLED"},local));
 assert.throws(()=>absoluteRescheduleDraft(source,"2020-01-01T10:00"));
 assert.throws(()=>absoluteRescheduleDraft(source,"2035-02-30T10:00"));
 const receipt={...row,mine:true,proposed_start:draft.proposed_start,original_start:source.starts_at,original_end:source.ends_at};
 const calls:string[]=[];
 const send:typeof fetch=async(url,init)=>{
  calls.push(init?.method??"GET");
  if(init?.method==="POST"){
   assert.equal(new Headers(init?.headers).get("Idempotency-Key"),id);
   assert.deepEqual(JSON.parse(String(init?.body)),draft);
   throw Error("synthetic lost successful acknowledgement");
  }
  assert.equal(new URL(String(url)).searchParams.get("receipt_id"),id);
  return response({booking:source,requests:[receipt]});
 };
 assert.equal((await proposeReschedule(session,booking,id,draft,()=>true,send)).state,"PENDING");
 assert.deepEqual(calls,["POST","GET"]);
 for(const incorrect of [{...receipt,id:booking},{...receipt,mine:false},{...receipt,original_start:newer.starts_at}]){
  await assert.rejects(proposeReschedule(session,booking,id,draft,()=>true,async(_,init)=>
   init?.method==="POST"?response(incorrect,201):response({booking:source,requests:[incorrect]})));
 }
 let rejected=0;await assert.rejects(proposeReschedule(session,booking,id,draft,()=>true,async()=>{rejected++;return response({},409);}));assert.equal(rejected,1);
 await assert.rejects(proposeReschedule(session,booking,id,{proposed_start:draft.proposed_start,expected_original_start:"",expected_original_end:""},()=>true,async()=>{assert.fail("unguarded call");}),/EXPECTATION_REQUIRED/);
});


test("strict Gregorian exact values reject invalid dates and preserve fractional minute boundaries",()=>{
 const source={booking_id:booking,state:"CONFIRMED" as const,starts_at:"2035-01-02T09:36:00.000000Z",ends_at:"2035-01-02T10:36:00.000000Z"};
 assert.equal(relativeRescheduleDraft(source,"later","0","0","1").proposed_start,"2035-01-02T09:37:00.000Z");
 assert.throws(()=>relativeRescheduleDraft({...source,starts_at:"2035-01-02T09:36:00.000001Z"},"later","0","0","1"),/кратно минуте/);
 for(const invalid of ["2035-02-29T09:36:00Z","2036-02-30T09:36:00Z","2035-01-02T24:00:00Z","2035-01-02T09:36:00+24:00"]){
  assert.equal(rescheduleAnchorMatches(source,{...source,starts_at:invalid}),false);
  assert.throws(()=>parseRescheduleSnapshot({booking:{...source,starts_at:invalid},requests:[]},booking));
 }
 const previousZone=process.env.TZ;
 try{
  process.env.TZ="America/New_York";
  assert.throws(()=>localMinuteToISO("2035-11-04T01:30"),/неоднозначно/);
  assert.throws(()=>localMinuteToISO("2035-03-11T02:30"),/нет/);
  assert.throws(()=>absoluteRescheduleDraft(source,"2035-01-03T10:00","Europe/Moscow"),/Часовой пояс изменился/);
 }finally{if(previousZone===undefined)delete process.env.TZ;else process.env.TZ=previousZone;}
});
