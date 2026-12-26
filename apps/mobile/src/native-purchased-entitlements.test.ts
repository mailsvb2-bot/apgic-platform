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

 test("free event owner history and grant use same signed API, never a foreign or stale capability",async()=>{
 const {readNativeFreeEventGrant}=await import("./native-live-registration-client.ts");
 const {freeLiveMayRequestEntry,freeLiveRegistrationLines}=await import("../../../packages/contracts/src/free-live-registration-history.ts");
 const item={id:identity,event_id:other,title:"Свободный вебинар",starts_at:timestamp,ends_at:new Date(Date.parse(timestamp)+3600000).toISOString(),registered_at:timestamp,event_state:"PUBLISHED",registration_state:"REGISTERED"};
 const page={identity_id:identity,observed_at:timestamp,items:[item]};
 const read=async(raw:unknown)=>readNativeEntitlementHistory(session,identity,"free-live-event-registrations","",()=>true,async(url,init)=>{
  const path=new URL(String(url)).pathname;assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  return reply(path==="/v1/client/personal"?personal():raw);
 });
 const value=await read(page);assert.equal(value.kind,"free-live-event-registrations");
 if(value.kind==="free-live-event-registrations"){assert.equal(freeLiveMayRequestEntry(value.page.items[0]),true);assert.ok(freeLiveRegistrationLines(value.page.items[0])[0].includes("зарегистрированы"))}
 await assert.rejects(read({...page,identity_id:other}),/LIVE_FREE_HISTORY_SESSION_CHANGED/);
 await assert.rejects(read({...page,items:[{...item,payment_status:"CAPTURED"}]}),/LIVE_FREE_HISTORY_INVALID/);
 const reg={id:identity,event_id:other,identity_id:identity,state:"REGISTERED",registered_at:timestamp,event_state:"PUBLISHED"};
 const grant={join_url:"https://join.invalid/room#ucr_join=synthetic",expires_at:new Date(Date.now()+60_000).toISOString(),role:"attendee"};
 const request=async(value:unknown,changed=false)=>{
  let reads=0,joins=0;
  const output=await readNativeFreeEventGrant(session,other,identity,identity,()=>true,async(url,init)=>{
   const path=new URL(String(url)).pathname;
   if(path==="/v1/client/personal")return reply(personal());
   assert.equal(new Headers(init?.headers).get("X-Live-Identity"),identity);
   if(path.endsWith("/registration")){reads++;return reply(changed&&reads===2?{...reg,state:"CANCELLED"}:reg)}
   assert.equal(path,"/v1/live-events/"+other+"/join");assert.equal(init?.method,"POST");joins++;return reply(value);
  });
  assert.equal(joins,1);return output;
 };
 assert.equal((await request(grant)).join_url,grant.join_url);
 await assert.rejects(request({...grant,join_url:"javascript:alert(1)"}),/LIVE_FREE_ENTRY_INVALID/);
 await assert.rejects(request({...grant,role:"host"}),/LIVE_FREE_ENTRY_INVALID/);
 await assert.rejects(request(grant,true),/LIVE_FREE_ENTRY_UNAVAILABLE/);
});

test("signed seller checkout readiness is owner scoped and cannot fabricate payout or ready state",async()=>{
 const {readNativeConsultationCheckoutReadiness}=await import("./native-consultation-checkout-readiness.ts");
 const {consultationCheckoutReadinessLines}=await import("../../../packages/contracts/src/consultation-checkout-readiness.ts");
 const item={offer_id:identity,product_id:other,topic_id:"anxiety",price_minor:190000,currency:"RUB",publication_state:"ELIGIBLE",binding_state:"APPROVED",route_state:"READY",configuration_state:"VERIFIED_LOCAL",checkout_enabled:true,webhook_enabled:true,checkout_state:"CONFIGURATION_READY",payout_state:"NOT_CONFIRMED"};
 const page={identity_id:identity,observed_at:timestamp,items:[item]};
 const read=async(raw:unknown)=>readNativeConsultationCheckoutReadiness(session,identity,"",()=>true,async(url,init)=>{
  const path=new URL(String(url)).pathname;assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  if(path==="/v1/client/personal")return reply(personal());
  assert.equal(path,"/v1/specialist/offers/readiness");assert.equal(new Headers(init?.headers).get("X-Specialist-Identity"),identity);return reply(raw);
 });
 const fresh=await read(page);assert.equal(fresh.items[0].checkout_state,"CONFIGURATION_READY");
 assert.ok(consultationCheckoutReadinessLines(fresh.items[0]).join(" ").includes("Готовность банковских выплат этим экраном не подтверждается"));
 await assert.rejects(read({...page,identity_id:other}),/CONSULTATION_READINESS_SESSION_CHANGED/);
 await assert.rejects(read({...page,items:[{...item,payout_state:"CONFIRMED"}]}),/CONSULTATION_READINESS_INVALID/);
 await assert.rejects(read({...page,items:[{...item,route_state:"HEALTH_STALE"}]}),/CONSULTATION_READINESS_INVALID/);
 await assert.rejects(read({...page,items:[{...item,terminal_key:"credential"}]}),/CONSULTATION_READINESS_INVALID/);
});
