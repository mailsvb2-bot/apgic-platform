import assert from "node:assert/strict";
import {test} from "node:test";
import {calendarLocalISO,calendarLocalDateTime,calendarMonthRange,exactCurrentSlot,parseSchedulePolicy,parseCalendarWorkspace,initialSchedulePolicy,schedulePolicyValid,parseScheduleMinute,scheduleSlotIncarnation,schedulePolicySame,conditionalSchedulePolicyRequest,conditionalScheduleSlotRequest,scheduleMutationAcknowledged,scheduleCreateMutationAcknowledged,scheduleMutationDefinitive,ScheduleConflict,ScheduleMutationRejected} from "../../../packages/contracts/src/specialist-calendar.ts";
import {nativeScheduleRequest,nativeReadSchedulePolicy} from "./native-specialist-availability-client.ts";
const owner="123e4567-e89b-42d3-a456-426614174001",foreign="123e4567-e89b-42d3-a456-426614174002",slot="123e4567-e89b-42d3-a456-426614174003",offer="123e4567-e89b-42d3-a456-426614174004";
test("saved clinician timezone is explicit, never device timezone",()=>{
 assert.equal(calendarLocalISO("2027-01-03T10:42","Europe/Moscow"),"2027-01-03T07:42:00.000Z");
 assert.equal(calendarLocalDateTime("2027-01-03T07:42:00Z","Europe/Moscow"),"2027-01-03T10:42:00");
 assert.deepEqual(calendarMonthRange("2027-03","Europe/Berlin"),{from:"2027-02-28T23:00:00.000Z",until:"2027-03-31T22:00:00.000Z"});
 assert.throws(()=>calendarLocalISO("2027-03-28T02:30","Europe/Berlin"),/не существует/);
 assert.throws(()=>calendarLocalISO("2027-10-31T02:30","Europe/Berlin"),/неоднозначно/);
 assert.throws(()=>calendarLocalISO("2027-02-30T12:00","Europe/Moscow"),/Некорректная дата/);
 assert.throws(()=>calendarLocalISO("2027-01-03T10:42","Not/Requested"),/./);
});
test("exact slot readback cannot be conflated across offer, time or owner",()=>{
 const start="2027-01-03T07:42:00Z",end="2027-01-03T08:42:00Z";
 const e={slot_id:slot,offer_id:offer,starts_at:start,ends_at:end,editable:true,availability:"BOOKABLE",bookable:true,priority:false};
 const range={from:"2027-01-03T07:41:59Z",until:"2027-01-03T07:42:01Z"};
 const view=parseCalendarWorkspace({identity_id:owner,...range,entries:[e]},range,owner)!;
 assert.equal(exactCurrentSlot(view.entries,offer,start,end)?.slot_id,slot);
 assert.equal(exactCurrentSlot(view.entries,foreign,start,end),null);
 assert.equal(exactCurrentSlot(view.entries,offer,start,"2027-01-03T08:43:00Z"),null);
 assert.equal(exactCurrentSlot([e,{...e,slot_id:foreign}],offer,start,end),null);
 assert.equal(parseCalendarWorkspace({identity_id:foreign,...range,entries:[e]},range,owner),null);
 assert.equal(parseCalendarWorkspace({identity_id:owner,...range,until:end,entries:[e]},range,owner),null);
 const safe=parseCalendarWorkspace({identity_id:owner,...range,entries:[{...e,private_evidence:"never retain"}]},range,owner)!;
 assert.equal("private_evidence" in safe.entries[0],false);
});
test("signed native calendar owner header and canonical origin remain scoped",async()=>{
 const p=initialSchedulePolicy("Europe/Moscow");p.end_minute=1440;
 assert.equal(schedulePolicyValid(p),true);assert.equal(parseScheduleMinute("24:00"),1440);
 assert.equal(parseScheduleMinute("24:01"),null);assert.equal(parseSchedulePolicy({identity_id:foreign,policy:p},owner),null);
 const seen:Array<{url:string;headers:Headers}>=[];
 const send:typeof fetch=async(url,init)=>{seen.push({url:String(url),headers:new Headers(init?.headers)});return new Response(JSON.stringify({identity_id:owner,policy:p}),{status:200});};
 const session={baseURL:"http://127.0.0.1:8089",sessionCookie:"__Host-apgic_session=synthetic"};
 assert.deepEqual(await nativeReadSchedulePolicy(session,owner,()=>true,send),p);
 assert.equal(seen[0].headers.get("X-Specialist-Schedule-Identity"),owner);
 assert.equal(seen[0].headers.get("Cookie"),session.sessionCookie);
 await assert.rejects(nativeScheduleRequest(session,"/v1/client/personal",owner,()=>true,{},send));
 await assert.rejects(nativeScheduleRequest({...session,baseURL:"https://example.test"},"/v1/specialist/schedule-policy",owner,()=>true,{},send));
 await assert.rejects(nativeScheduleRequest(session,"/v1/specialist/schedule-policy",owner,()=>false,{},send));
 assert.equal(seen.length,1);
});

test("conditional availability uses precise slot incarnation and full policy, never timestamp reconstruction",()=>{
 const start="2027-01-03T07:42:00Z",end="2027-01-03T08:42:00Z",created="2026-12-27T13:04:00.123456Z";
 const e={slot_id:slot,offer_id:offer,starts_at:start,ends_at:end,slot_created_at:created,editable:true,availability:"BOOKABLE",bookable:true};
 const policy=initialSchedulePolicy("Europe/Moscow"),range={from:"2027-01-03T07:41:59Z",until:"2027-01-03T07:42:01Z"};
 const parsed=parseCalendarWorkspace({identity_id:owner,...range,entries:[e]},range,owner)!.entries[0];
 assert.equal(scheduleSlotIncarnation(parsed).created_at,created);
 const request=conditionalScheduleSlotRequest(policy,offer,start,end,parsed,true);
 assert.equal(request.path,"/v1/specialist/slots/"+slot+"/change-unused");
 assert.equal(request.method,"POST");
 assert.deepEqual(request.body,{action:"REMOVE",expected_policy:policy,expected_slot:{offer_id:offer,starts_at:start,ends_at:end,created_at:created}});
 const aba={...parsed,slot_created_at:"2026-12-27T13:04:00.123457Z"};
 assert.notDeepEqual(conditionalScheduleSlotRequest(policy,offer,start,end,aba,true).body,request.body);
 assert.throws(()=>conditionalScheduleSlotRequest(policy,offer,start,end,{...parsed,slot_created_at:undefined},true));
 assert.throws(()=>conditionalScheduleSlotRequest(policy,offer,start,end,{...parsed,booking_id:foreign},true));
 assert.throws(()=>conditionalScheduleSlotRequest(policy,foreign,start,end,parsed,false));
 const create=conditionalScheduleSlotRequest(null,offer,start,end);
 assert.equal(create.path,"/v1/specialist/offers/"+offer+"/slots/confirmed-owner");
 assert.equal(create.body.expected_policy,null);
 const next={...policy,max_meetings:7};
 assert.equal(schedulePolicySame(policy,next),false);assert.equal(schedulePolicySame(policy,{...policy}),true);
 assert.equal(schedulePolicySame(null,policy),false);
 assert.deepEqual(conditionalSchedulePolicyRequest(policy,next).body,{expected_policy:policy,policy:next});
});
test("only explicit create overlap preserves draft; stale, malformed and all existing-slot conflicts require refresh",async()=>{
 const response=(code:string)=>new Response(JSON.stringify({code}),{status:409,headers:{"Content-Type":"application/json"}});
 await assert.rejects(scheduleCreateMutationAcknowledged(response("SPECIALIST_SLOT_CONFLICT")),cause=>cause instanceof ScheduleMutationRejected&&scheduleMutationDefinitive(cause)&&cause.message.includes("Время пересекается"));
 for(const code of ["SPECIALIST_SCHEDULE_STALE","SPECIALIST_OFFER_NOT_ELIGIBLE","UNKNOWN"]){
  await assert.rejects(scheduleCreateMutationAcknowledged(response(code)),ScheduleConflict);
 }
 await assert.rejects(scheduleCreateMutationAcknowledged(new Response("not JSON",{status:409})),ScheduleConflict);
 await assert.rejects(scheduleCreateMutationAcknowledged(new Response(null,{status:404})),ScheduleMutationRejected);
 assert.throws(()=>scheduleMutationAcknowledged(response("SPECIALIST_SLOT_CONFLICT")),ScheduleConflict);
 assert.equal(await scheduleCreateMutationAcknowledged(new Response(null,{status:503})),false);
 assert.equal(await scheduleCreateMutationAcknowledged(new Response(null,{status:201})),true);
});
test("conditional route never retries legacy on definitive stale or old server",async()=>{
 const p=initialSchedulePolicy(),m=conditionalSchedulePolicyRequest(null,p);
 const session={baseURL:"http://127.0.0.1:8089",sessionCookie:"__Host-apgic_session=synthetic"};
 const seen:string[]=[];
 const send:typeof fetch=async(url,init)=>{seen.push(String(url));assert.equal(new Headers(init?.headers).get("X-Specialist-Schedule-Identity"),owner);assert.equal(init?.redirect,"error");return new Response(null,{status:404});};
 const result=await nativeScheduleRequest(session,m.path,owner,()=>true,{method:m.method,body:JSON.stringify(m.body)},send);
 assert.throws(()=>scheduleMutationAcknowledged(result),/не поддерживает/);assert.equal(seen.length,1);assert.ok(seen[0].endsWith("/confirmed-owner"));
 assert.throws(()=>scheduleMutationAcknowledged(new Response(null,{status:409})),ScheduleConflict);
 for(const status of [301,302,303,307,308]){
  assert.throws(()=>scheduleMutationAcknowledged(new Response(null,{status})),cause=>scheduleMutationDefinitive(cause));
 }
 assert.equal(scheduleMutationAcknowledged(new Response(null,{status:503})),false);
 assert.equal(scheduleMutationAcknowledged(new Response(null,{status:204})),true);
 assert.equal(scheduleMutationDefinitive(new ScheduleConflict()),true);
 assert.equal(scheduleMutationDefinitive(new Error("network")),false);
});
