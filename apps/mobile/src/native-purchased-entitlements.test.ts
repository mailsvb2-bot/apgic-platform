import test from "node:test";
import assert from "node:assert/strict";
import {readNativeEntitlementHistory,nativeEntitlementFreshMS} from "./native-purchased-entitlements.ts";
const identity="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002";
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
const personal=(id=identity)=>({identity_id:id,as_of:"2026-12-25T13:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
const timestamp="2026-12-25T13:00:00Z";
const sub={identity_id:identity,scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:timestamp,items:[{entitlement_id:identity,product_ref:"catalog/subscription",access_state:"HOLD",access_allowed:false,purchase_recorded_at:timestamp,period_end_known:false,management:{entitlement_id:identity,action:"MANAGE_EXTERNALLY",management_target:"https://apps.apple.com/account/subscriptions",billing_cancelled_by_apgic:false,reason_code:"EXTERNAL_STORE_MANAGEMENT_AVAILABLE"}}]};
const pkg={scope:"VERIFIED_AI_SESSION_PACKAGES",identity_id:identity,checkout_state:"STORE_CHECKOUT_UNAVAILABLE",observed_at:timestamp,items:[{entitlement_id:identity,product_id:other,order_id:"00000000-0000-4000-8000-000000000003",amount_minor:10000,currency:"RUB",store_method:"APPLE_IAP",verified_at:"2026-12-25T10:00:01Z",captured_at:"2026-12-25T10:00:00Z",valid_until:"2026-12-25T13:00:10Z",state:"ACTIVE",purchased_units:3,reserved_units:1,consumed_units:1,available_units:1}]};
const reply=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status});
test("native subscription and package views use current signed identity, canonical API, no writes or cache",async()=>{
 for(const kind of ["subscriptions","ai-packages"] as const){
  const paths:string[]=[];
  const data=await readNativeEntitlementHistory(session,identity,kind,"",()=>true,async(url,init)=>{
   const path=new URL(String(url)).pathname; paths.push(path);
   assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
   assert.equal(init?.cache,"no-store");assert.equal(init?.credentials,"include");
   assert.ok(!init?.method||init.method==="GET");
   return reply(path==="/v1/client/personal"?personal():kind==="subscriptions"?sub:pkg);
  });
  assert.deepEqual(paths,["/v1/client/personal","/v1/finance/"+kind,"/v1/client/personal"]);
  assert.equal(data.kind,kind);assert.equal(nativeEntitlementFreshMS(data),5000);
 }
});
test("rejects account change before or after verified entitlement read",async()=>{
 let count=0;
 await assert.rejects(readNativeEntitlementHistory(session,identity,"subscriptions","",()=>true,async()=>{count++;return reply(personal(other));}),/SESSION_CHANGED/);
 assert.equal(count,1);
 let scopeReads=0;
 await assert.rejects(readNativeEntitlementHistory(session,identity,"ai-packages","",()=>true,async(url)=>{
  return reply(String(url).includes("/v1/client/personal")?personal(++scopeReads===1?identity:other):pkg);
 }),/SESSION_CHANGED/);
 assert.equal(scopeReads,2);
 await assert.rejects(readNativeEntitlementHistory(session,identity,"ai-packages","",()=>true,async(url)=>reply(String(url).includes("/v1/client/personal")?personal():{...pkg,identity_id:other})),/SESSION_CHANGED/);
 await assert.rejects(readNativeEntitlementHistory(session,identity,"subscriptions","",()=>true,async(url)=>reply(String(url).includes("/v1/client/personal")?personal():{...sub,identity_id:other})),/SESSION_CHANGED/);
});
test("401 rejects private data and malformed finance response fails closed",async()=>{
 await assert.rejects(readNativeEntitlementHistory(session,identity,"subscriptions","",()=>true,async(url)=>String(url).includes("/v1/client/personal")?reply(personal()):reply(null,401)),/SESSION_LOST/);
 await assert.rejects(readNativeEntitlementHistory(session,identity,"ai-packages","",()=>true,async(url)=>reply(String(url).includes("/v1/client/personal")?personal():{...pkg,items:[{...pkg.items[0],available_units:999}]})),/AI_PACKAGE_HISTORY_INVALID/);
});
test("invalid cursor, stale view and timeout never return purchase data",async()=>{
 const noRequest=async()=>{assert.fail("invalidated request escaped");};
 await assert.rejects(readNativeEntitlementHistory(session,identity,"subscriptions","../foreign",()=>true,noRequest),/SCOPE_INVALID/);
 await assert.rejects(readNativeEntitlementHistory(session,identity,"subscriptions","",()=>false,noRequest),/SCOPE_INVALID/);
 let abort:AbortSignal|undefined;
 await assert.rejects(readNativeEntitlementHistory(session,identity,"ai-packages","",()=>true,async(url,init)=>{
  if(String(url).includes("/v1/client/personal"))return reply(personal());
  abort=init?.signal??undefined;return new Promise<Response>(()=>{});
 },20),/HISTORY_TIMEOUT/);
 assert.equal(abort?.aborted,true);
});

test("both purchase projections stay bounded to the next owner proof, never beyond package term",async()=>{
 const near={...pkg,items:[{...pkg.items[0],valid_until:"2026-12-25T13:00:02Z"}]};
 const value=await readNativeEntitlementHistory(session,identity,"ai-packages","",()=>true,async(url)=>reply(String(url).includes("/v1/client/personal")?personal():near));
 assert.equal(nativeEntitlementFreshMS(value),2000);
 for(const kind of ["subscriptions","ai-packages"] as const){
  for(const status of [401,403])await assert.rejects(readNativeEntitlementHistory(session,identity,kind,"",()=>true,async(url)=>String(url).includes("/v1/client/personal")?reply(personal()):reply(null,status)),/SESSION_LOST/);
  await assert.rejects(readNativeEntitlementHistory(session,identity,kind,"",()=>true,async(url)=>String(url).includes("/v1/client/personal")?reply(personal()):reply(null,503)),/HISTORY_UNAVAILABLE/);
 }
});

test("native paid live event history preserves canonical owner, payment and refund distinction",async()=>{
 const accepted={identity_id:identity,observed_at:timestamp,items:[{id:identity,event_id:other,product_id:other,title:"Подтверждённый вебинар",price_minor:52000,currency:"RUB",state:"CONSUMED",expires_at:timestamp,payment_available:false,payment_status:"CAPTURED",refund_status:"NONE",registration_state:"REGISTERED",payment_verified:true,event_state:"PUBLISHED",starts_at:timestamp}]};
 const paths:string[]=[];
 const data=await readNativeEntitlementHistory(session,identity,"live-event-purchases","",()=>true,async(url,init)=>{
   const path=new URL(String(url)).pathname;paths.push(path);
   assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
   assert.equal(init?.cache,"no-store"); assert.ok(!init?.method||init.method==="GET");
   return reply(path==="/v1/client/personal"?personal():accepted);
 });
 assert.deepEqual(paths,["/v1/client/personal","/v1/live-events/me/purchases","/v1/client/personal"]);
 assert.equal(data.kind,"live-event-purchases");assert.equal(nativeEntitlementFreshMS(data),5000);
 const acceptedResponse=async(page:unknown)=>readNativeEntitlementHistory(session,identity,"live-event-purchases","",()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal():page));
 await assert.rejects(acceptedResponse({...accepted,identity_id:other}),/SESSION_CHANGED/);
 await assert.rejects(acceptedResponse({...accepted,items:[{...accepted.items[0],refund_status:"REQUESTED"}]}),/LIVE_PURCHASE_INVALID/);
 const notice={purpose:"LIVE_EVENT_REGISTERED",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED"};
 await acceptedResponse({...accepted,items:[{...accepted.items[0],notices:[notice]}]});
 await assert.rejects(acceptedResponse({...accepted,items:[{...accepted.items[0],notices:[{...notice,state:"DELIVERED"}]}]}),/LIVE_EVENT_NOTICE_INVALID/);
 await assert.rejects(acceptedResponse({...accepted,items:[{...accepted.items[0],payment_verified:false,event_state:"CANCELLED",notices:[notice]}]}),/LIVE_PURCHASE_INVALID/);
 let scopeReads=0;
 await assert.rejects(readNativeEntitlementHistory(session,identity,"live-event-purchases","",()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal(++scopeReads===1?identity:other):accepted)),/SESSION_CHANGED/);
 assert.equal(scopeReads,2);
});

test("native signed subscription notice is current and cannot assert external delivery",async()=>{
 const valid={...sub,items:[{...sub.items[0],provider_observed_at:timestamp,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_HOLD",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED"}}]};
 const read=async(value:unknown)=>readNativeEntitlementHistory(session,identity,"subscriptions","",()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal():value));
 const result=await read(valid);assert.equal(result.kind,"subscriptions");
 if(result.kind==="subscriptions")assert.equal(result.page.items[0].lifecycle_notice?.state,"TRANSPORT_NOT_CONFIGURED");
 await assert.rejects(read({...valid,items:[{...valid.items[0],lifecycle_notice:{...valid.items[0].lifecycle_notice,state:"DELIVERED"}}]}),/SUBSCRIPTION_HISTORY_INVALID/);
});

 test("native signed live registration binds current owner and rejects stale delivery",async()=>{
 const {readNativeLiveRegistration}=await import("./native-live-registration-client.ts");
 const notice={purpose:"LIVE_EVENT_REMINDER",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED",reminder_code:"PT15M"};
 const reg={id:identity,event_id:other,identity_id:identity,state:"REGISTERED",registered_at:timestamp,event_state:"PUBLISHED",notices:[notice]};
 const read=async(raw:unknown)=>readNativeLiveRegistration(session,other,()=>true,undefined,async(url,init)=>{
   const path=new URL(String(url)).pathname;
   if(path==="/v1/client/personal")return reply(personal());
   assert.equal(path,"/v1/live-events/"+other+"/registration");assert.equal(new Headers(init?.headers).get("X-Live-Identity"),identity);assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
   return reply(raw);
 });
 const value=await read(reg);assert.deepEqual(value?.notices,[notice]);
 await assert.rejects(read({...reg,event_state:"CANCELLED"}),/LIVE_REGISTRATION_INVALID/);
 await assert.rejects(read({...reg,identity_id:other}),/LIVE_REGISTRATION_INVALID/);
 await assert.rejects(read({...reg,notices:[{...notice,state:"DELIVERED"}]}),/LIVE_EVENT_NOTICE_INVALID/);
});
