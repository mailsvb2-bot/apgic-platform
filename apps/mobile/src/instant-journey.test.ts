import test from "node:test";
import assert from "node:assert/strict";
import {createInstantOperationScope,createInstantDispatch,loadInstantClientView,prepareInstantCanonicalBooking,verifyInstantSpecialistDispatch,instantJSON, type InstantDispatch} from "./instant-now-client.ts";
const uuid=(n:number)=>"00000000-0000-4000-8000-"+String(n).padStart(12,"0");
const id=uuid(1),key=uuid(2),client=uuid(3),intent=uuid(4),specialist=uuid(5),offer=uuid(6),booking=uuid(7),hold=uuid(8),order=uuid(9),slot=uuid(10);
const now=Date.now(),expires=new Date(now+5*60e3).toISOString(),starts=new Date(now+20*60e3).toISOString(),ends=new Date(now+25*60e3).toISOString();
const config={baseURL:"http://127.0.0.1:8080",sessionCookie:"synthetic"};
const accepted:InstantDispatch={id,request_key:key,client_identity_id:client,help_intent_id:intent,specialist_identity_id:specialist,offer_id:offer,topic_id:"anxiety",price_minor:190000,currency:"RUB",state:"ACCEPTED",next_action:"PAY_REAL_PROVIDER_REQUIRED",expires_at:expires,room_ready:false};
const expired:InstantDispatch={...accepted,state:"EXPIRED",next_action:"RETRY_OR_BOOK_LATER"};
const response=(body:unknown,status=200)=>new Response(JSON.stringify(body),{status,headers:{"Content-Type":"application/json"}});
const f=(state:InstantDispatch["state"],paid:boolean)=>({dispatch_id:id,dispatch_state:state,booking_id:booking,booking_state:paid?"CONFIRMED":"HELD",payment_verified:paid,next_action:paid?"USE_R3_BOOKING_ACCESS_GATE":"AWAIT_VERIFIED_PROVIDER_PAYMENT",room_ready:false});
const b=(paid:boolean)=>({booking_id:booking,hold_id:hold,state:paid?"CONFIRMED":"HELD",hold_expires_at:expires,starts_at:starts,ends_at:ends});
const h={id:hold,booking_id:booking,booking_state:"HELD",expires_at:expires,client_identity_id:client,state:"CONSUMED"};
const o={order_id:order,booking_id:booking,booking_state:"CONFIRMED",payment_state:"CAPTURED",amount_minor:190000,currency:"RUB",provider_id:"TBANK",payment_method:"BANK_CARD"};
const fake=(fn:(path:string,method:string,body:unknown)=>Response|Promise<Response>)=>((url:RequestInfo|URL,init?:RequestInit)=>fn(new URL(String(url)).pathname,init?.method??"GET",init?.body?JSON.parse(String(init.body)):null)) as typeof fetch;
test("ambiguous request recovers only exact signed original idempotency key and does not send twice",async()=>{
 let posts=0;const send=fake((path,method,body)=>{if(method==="POST"){posts++;assert.deepEqual(body,{help_intent_id:intent,request_key:key});throw Error("lost");}assert.equal(path,"/v1/instant/active");return response(accepted);});
 assert.equal((await createInstantDispatch(intent,key,config,()=>true,send)).id,id);assert.equal(posts,1);
 await assert.rejects(createInstantDispatch(intent,key,config,()=>true,fake((_,method)=>{if(method==="POST")throw Error("lost");return response({...accepted,request_key:uuid(20)});})),/lost/);
});
test("signed paid appointment survives expired Duty offer; refund/wrong order never grants access",async()=>{
 const get=(orderView:unknown)=>fake(path=>path.endsWith("/active")?response(expired):path.endsWith("/fulfillment")?response(f("EXPIRED",true)):path.endsWith("/order")?response(orderView):response(b(true)));
 let v=await loadInstantClientView(config,null,()=>true,get(o));assert.equal(v?.booking?.booking_id,booking);assert.equal(v?.mayOpenConsultation,true);assert.equal(v?.fulfillment?.room_ready,false);
 v=await loadInstantClientView(config,null,()=>true,get({...o,refund_state:"REQUESTED"}));assert.equal(v?.mayOpenConsultation,false);
 v=await loadInstantClientView(config,null,()=>true,get({...o,amount_minor:1}));assert.equal(v?.mayOpenConsultation,false);
 v=await loadInstantClientView(config,null,()=>true,get({...o,booking_id:uuid(23)}));assert.equal(v?.mayOpenConsultation,false);
});
test("same canonical held booking resumes checkout; lost handoff receipt reconciles exact original slot, never another POST",async()=>{
 let posts=0;
 const get=fake((path,method)=>{if(method==="POST"){posts++;throw Error("lost");}return path.endsWith("/fulfillment")?response(f("ACCEPTED",false)):path.includes("/slot-holds/")?response(h):path.includes("/bookings/")?response(b(false)):response(accepted);});
 const view=await prepareInstantCanonicalBooking(accepted,{id:slot,starts_at:starts,ends_at:ends},config,()=>true,get);assert.equal(view.hold?.id,hold);assert.equal(view.booking?.booking_id,booking);assert.equal(posts,1);
 await assert.rejects(prepareInstantCanonicalBooking(accepted,{id:slot,starts_at:new Date(now+40*60e3).toISOString(),ends_at:new Date(now+45*60e3).toISOString()},config,()=>true,get),/DUTY_HANDOFF_READBACK_INVALID/);
 await assert.rejects(loadInstantClientView(config,accepted,()=>true,fake(path=>path.endsWith("/fulfillment")?response(f("ACCEPTED",false)):path.includes("/slot-holds/")?response({...h,client_identity_id:uuid(21)}):path.includes("/bookings/")?response(b(false)):response(accepted))),/DUTY_HOLD_READBACK_INVALID/);
});
test("session generation fences late polls and role/account switch, allows only one read at a time", async()=>{
 const scope=createInstantOperationScope(),poll=scope.read()!;assert.equal(scope.read(),null);
 let release:(v:Response)=>void=()=>{};const delayed=instantJSON(config,"/v1/instant/active","GET",undefined,poll,fake(()=>new Promise(r=>release=r)));
 const mutation=scope.write()!;assert.equal(poll(),false);assert.equal(scope.read(),null);release(response(accepted));await assert.rejects(delayed,/DUTY_CONTEXT_CHANGED/);scope.finishRead(poll);scope.finish(mutation);
 const fresh=scope.read()!;assert.equal(fresh(),true);scope.invalidate();assert.equal(fresh(),false);assert.equal(scope.read()?.(),true);
});
test("specialist inbox cannot expose private client scope",()=>{
 const {request_key:_,client_identity_id:__,help_intent_id:___,...safe}=accepted;
 assert.equal(verifyInstantSpecialistDispatch(safe).id,id);
 assert.throws(()=>verifyInstantSpecialistDispatch({...safe,client_identity_id:client}),/DUTY_SPECIALIST_PRIVACY_INVALID/);
 assert.throws(()=>verifyInstantSpecialistDispatch({...safe,room_ready:true}),/DUTY_QUOTE_INVALID/);
});
