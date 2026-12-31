import assert from "node:assert/strict";
import test from "node:test";
import {reserveNativePublicSlot,fetchNativePublicOffers,fetchNativePublicSpecialist,fetchNativeSpecialistDirectory,specialistBookingHandoffURL} from "./mobile-specialist-directory.ts";
const profile={id:"sp-1",display_name:"Анна",profession_code:"PSYCHOLOGIST",headline:"",
 about:"",experience_years:0,languages:["ru"],limitations:[],published_topics:["anxiety"],verified_review_count:0};
function reply(body:unknown,status=200){return new Response(JSON.stringify(body),{status,headers:{"content-type":"application/json"}})}
test("native directory reads public verified server projection, never local claims",async()=>{
 const previous=globalThis.fetch;
 globalThis.fetch=async input=>{
  assert.match(String(input),/\/v1\/specialists\?limit=10&offset=0&topic=anxiety/);
  return reply({profiles:[profile],topic:"anxiety",limit:10,offset:0,has_more:false,policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC"});
 };
 try{
  const directory=await fetchNativeSpecialistDirectory("https://apgic.ru","anxiety");
  assert.equal(directory.profiles[0].display_name,"Анна");
 }finally{globalThis.fetch=previous}
});
test("native never accepts leaking evidence or unreviewed identity in public card",async()=>{
 const previous=globalThis.fetch;
 globalThis.fetch=async()=>reply({profiles:[{...profile,evidence_refs:["private"]}],topic:"anxiety",policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC"});
 try{await assert.rejects(fetchNativeSpecialistDirectory("https://apgic.ru","anxiety"),/DIRECTORY_INVALID/)}
 finally{globalThis.fetch=previous}
});
test("native removed publication returns no profile",async()=>{
 const previous=globalThis.fetch;
 globalThis.fetch=async()=>reply({code:"SPECIALIST_NOT_PUBLIC"},404);
 try{assert.equal(await fetchNativePublicSpecialist("https://apgic.ru","sp-1"),null)}
 finally{globalThis.fetch=previous}
});

test("native reads only current PostgreSQL-backed prices and unheld public slots",async()=>{
 const old=globalThis.fetch;
 globalThis.fetch=async()=>reply({
  specialist_id:"sp-1",availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",
  offers:[{id:"offer-1",topic_id:"anxiety",currency:"RUB",price_minor:250000,
   slots:[{slot_id:"slot-1",starts_at:"2026-12-14T11:00:00Z",ends_at:"2026-12-14T12:00:00Z"}]}]});
 try{
  const result=await fetchNativePublicOffers("https://example.invalid","sp-1");
  assert.equal(result?.offers[0].price_minor,250000);
  assert.equal(result?.offers[0].slots.length,1);
 }finally{globalThis.fetch=old}
});
test("native public offers fail closed on fabricated or unauthorized pricing",async()=>{
 const old=globalThis.fetch;
 globalThis.fetch=async()=>reply({
  specialist_id:"sp-1",availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",
  offers:[{id:"offer-1",topic_id:"anxiety",currency:"RUB",price_minor:0,slots:[]}]});
 try{
  await assert.rejects(fetchNativePublicOffers("https://example.invalid","sp-1"),/SPECIALIST_OFFERS_INVALID/);
 }finally{globalThis.fetch=old}
});

test("native hands off the exact priced offer without granting booking entitlement",()=>{
 const specialist="00000000-0000-0000-0000-000000000011";
 const offer="00000000-0000-0000-0000-000000000022";
 assert.equal(specialistBookingHandoffURL("https://apgic.ru/",specialist,offer),
  `https://apgic.ru/?specialist_id=${specialist}&offer_id=${offer}#start`);
 assert.equal(specialistBookingHandoffURL("https://apgic.ru",specialist),
  `https://apgic.ru/?specialist_id=${specialist}#start`);
 assert.throws(()=>specialistBookingHandoffURL("https://apgic.ru",specialist,"javascript:alert(1)"),
  /SPECIALIST_HANDOFF_INVALID/);
});

test("native checkout opens only for an active unexpired receipt of the selected slot",async()=>{
 const session={baseURL:"https://apgic.ru",sessionCookie:"synthetic"};
 const owner="aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",intent="bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",offer="cccccccc-cccc-4ccc-8ccc-cccccccccccc";
 const slot="dddddddd-dddd-4ddd-8ddd-dddddddddddd-slot-20270101T1030Z";
 const receipt={id:"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee",booking_id:"ffffffff-ffff-4fff-8fff-ffffffffffff",client_identity_id:owner,slot_id:slot,help_intent_id:intent,offer_id:offer,state:"ACTIVE",
  booking_state:"HELD",expires_at:new Date(Date.now()+60000).toISOString(),reason_code:"BOOK_HOLD_ACQUIRED"};
 let calls=0;
 const send:typeof fetch=async (input,init)=>{
  calls++;
  assert.equal(String(input),"https://apgic.ru/v1/slot-holds/confirmed-request");
  assert.deepEqual(JSON.parse(String(init?.body)),{help_intent_id:intent,slot_id:slot,offer_id:offer});
  assert.equal(new Headers(init?.headers).get("Cookie"),"synthetic");
  assert.equal(new Headers(init?.headers).get("X-Booking-Identity"),owner);
  return reply(receipt);
 };
 assert.deepEqual(await reserveNativePublicSlot(session,intent,slot,owner,offer,()=>true,send),receipt);
 for(const wrong of [{slot_id:"slot-2"},{state:"EXPIRED"},{booking_state:"CONFIRMED"},{expires_at:"2000-01-01"},{client_identity_id:""},{client_identity_id:"different-owner"},{help_intent_id:"other"},{offer_id:"other"}]){
  await assert.rejects(reserveNativePublicSlot(session,intent,slot,owner,offer,()=>true,async()=>reply({...receipt,...wrong})),/Резерв не подтверждён/);
 }
 await assert.rejects(reserveNativePublicSlot(session,intent,slot,owner,offer,()=>false,send),/Сеанс записи изменился/);
 assert.equal(calls,1);
 let methods:string[]=[];
 const lost:typeof fetch=async(input,init)=>{
   methods.push(init?.method??"GET");
   if(init?.method==="POST")throw Error("lost ACK");
   const q=new URL(String(input)).searchParams;
   assert.equal(q.get("help_intent_id"),intent);assert.equal(q.get("slot_id"),slot);assert.equal(q.get("offer_id"),offer);
   return reply(receipt);
 };
 assert.deepEqual(await reserveNativePublicSlot(session,intent,slot,owner,offer,()=>true,lost),receipt);
 assert.deepEqual(methods,["POST","GET"]);
 methods=[];
 assert.deepEqual(await reserveNativePublicSlot(session,intent,slot,owner,offer,()=>true,lost,true),receipt);
 assert.deepEqual(methods,["GET"]);

});

test("late reservation response from an earlier account view is discarded",async()=>{
 const owner="aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",intent="bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",offer="cccccccc-cccc-4ccc-8ccc-cccccccccccc";
 const slot="dddddddd-dddd-4ddd-8ddd-dddddddddddd-slot-20270101T1030Z";
 let active=true,calls=0;
 const pending=reserveNativePublicSlot({baseURL:"https://apgic.ru"},intent,slot,owner,offer,()=>active,async()=>{
  calls++;active=false;return reply({id:"old"});
 });
 await assert.rejects(pending,/Сеанс записи изменился/);assert.equal(calls,1);
});

test("native can navigate the second verified page and refuses a stale or fabricated page",async()=>{
 const previous=globalThis.fetch;
 const second={...profile,id:"sp-11",display_name:"Второй специалист"};
 const expected={profiles:[second],topic:"anxiety",limit:10,offset:10,has_more:false,policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC"};
 let body:unknown=expected;
 globalThis.fetch=async input=>{
  assert.match(String(input),/\/v1\/specialists\?limit=10&offset=10&topic=anxiety/);
  return reply(body);
 };
 try{
  const result=await fetchNativeSpecialistDirectory("https://apgic.ru","anxiety",undefined,10);
  assert.equal(result.profiles[0].id,"sp-11");
  for(const incompatible of [{offset:0},{topic:"sleep"},{limit:20},{policy_version:"obsolete"},{has_more:true},
    {profiles:[{...second,published_topics:["sleep"]}]},{profiles:[second,second]},{profiles:[{...second,identity_id:"private"}]}]){
   body={...expected,...incompatible};
   await assert.rejects(fetchNativeSpecialistDirectory("https://apgic.ru","anxiety",undefined,10),/DIRECTORY_INVALID/);
  }
  await assert.rejects(fetchNativeSpecialistDirectory("https://apgic.ru","anxiety",undefined,1010),/DIRECTORY_INVALID/);
 }finally{globalThis.fetch=previous}
});

test("profile and offers are read only for the selected specialist and confirmed topics",async()=>{
 const old=globalThis.fetch;
 let body:unknown={...profile,id:"other"};
 globalThis.fetch=async()=>reply(body);
 try{
  await assert.rejects(fetchNativePublicSpecialist("https://apgic.ru","sp-1"),/PROFILE_INVALID/);
  body={...profile,trust_passport:{policy_version:"ranking-v2",topics:[{topic_id:"anxiety",documented:true,academy_courses:1}],
   completed:1,reliability_sample:1,reliability_percent:100}};
  await assert.rejects(fetchNativePublicSpecialist("https://apgic.ru","sp-1"),/PROFILE_INVALID/);
  body={...profile,trust_passport:{policy_version:"ranking-v2",topics:[{topic_id:"anxiety",documented:true,academy_courses:1}],completed:5,reliability_sample:5,reliability_percent:100}};
  assert.equal((await fetchNativePublicSpecialist("https://apgic.ru","sp-1"))?.trust_passport?.completed,5);
  body={specialist_id:"sp-1",availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",offers:[{id:"offer",topic_id:"sleep",currency:"RUB",price_minor:250000,slots:[{slot_id:"slot",starts_at:"2026-12-24T11:00:00Z",ends_at:"2026-12-24T12:00:00Z"}]}]};
  await assert.rejects(fetchNativePublicOffers("https://apgic.ru","sp-1",undefined,["anxiety"]),/OFFERS_INVALID/);
  globalThis.fetch=async()=>reply({code:"SPECIALIST_NOT_PUBLIC"},404);
  assert.equal(await fetchNativePublicOffers("https://apgic.ru","sp-1"),null);
 }finally{globalThis.fetch=old}
});

test("all confirmed supported topics are navigable, only the current intent permits selection",async()=>{
 const {confirmedSpecialistTopics,selectConfirmedSpecialistTopic}=await import("../../../packages/contracts/src/public-marketplace.ts");
 const topics=["custom:work","anxiety","sleep","anxiety"];
 assert.deepEqual(confirmedSpecialistTopics(topics),["anxiety","sleep"]);
 assert.equal(selectConfirmedSpecialistTopic(topics,"sleep"),"sleep");
 assert.equal(selectConfirmedSpecialistTopic(topics,"career"),"anxiety");
 assert.equal(selectConfirmedSpecialistTopic(["custom:work"],"sleep"),"");
 const old=globalThis.fetch;
 const sleep={...profile,published_topics:["sleep"]};
 globalThis.fetch=async input=>{
  assert.match(String(input),/topic=sleep$/);
  return reply({profiles:[sleep],topic:"sleep",limit:10,offset:0,has_more:false,policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC"});
 };
 try{assert.deepEqual((await fetchNativeSpecialistDirectory("https://apgic.ru",selectConfirmedSpecialistTopic(topics,"sleep"))).profiles,[sleep]);}
 finally{globalThis.fetch=old}
});
