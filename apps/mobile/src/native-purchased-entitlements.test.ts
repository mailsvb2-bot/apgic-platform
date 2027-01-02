import test from "node:test";
import assert from "node:assert/strict";
import {readNativeEntitlementHistory,readNativeEntitlementView,nativeEntitlementFreshMS} from "./native-purchased-entitlements.ts";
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
 const revoke={...valid,items:[{...valid.items[0],access_state:"REVOKED",access_allowed:false,lifecycle_notice:{...valid.items[0].lifecycle_notice,purpose:"STORE_SUBSCRIPTION_REVOKED"}}]};
 const revoked=await read(revoke);
 if(revoked.kind!=="subscriptions")throw Error("wrong entitlement kind");
 assert.equal(revoked.page.items[0].access_allowed,false);
 assert.equal(revoked.page.items[0].lifecycle_notice?.purpose,"STORE_SUBSCRIPTION_REVOKED");
 await assert.rejects(read({...revoke,items:[{...revoke.items[0],access_allowed:true}]}),/SUBSCRIPTION_HISTORY_INVALID/);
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

test("native recovery timeline validates historical vs current store observations",async()=>{
 const event={event_id:identity,occurred_at:timestamp,state_after:"HOLD",current:true};
 const item={...sub.items[0],provider_observed_at:timestamp,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_HOLD",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED"},observation_history:{items:[event,{...event,event_id:other,state_after:"GRACE",current:false}],truncated:false}};
 const read=async(value:unknown)=>readNativeEntitlementHistory(session,identity,"subscriptions","",()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal():value));
 const result=await read({...sub,items:[item]});assert.equal(result.kind,"subscriptions");
 if(result.kind==="subscriptions")assert.equal(result.page.items[0].observation_history?.items[1].current,false);
 await assert.rejects(read({...sub,items:[{...item,observation_history:{items:[{...event,state_after:"GRACE"}],truncated:false}}]}),/SUBSCRIPTION_HISTORY_INVALID/);
});

test("native exact live purchase recovers only current signed buyer and expected hold",async()=>{
 const {readNativeLivePurchaseDetail}=await import("./native-live-purchase-detail.ts");
 const item={id:identity,event_id:other,product_id:other,title:"Исходный резерв",price_minor:52000,currency:"RUB",state:"CANCELLED",expires_at:timestamp,payment_available:false,payment_status:"CAPTURED",refund_status:"SUCCEEDED",registration_state:"NONE",payment_verified:false,event_state:"PUBLISHED",starts_at:timestamp};
 const detail={identity_id:identity,observed_at:timestamp,item,hold_created_at:timestamp,current_reservation:false,order_id:other,order_recorded_at:timestamp,captured_amount_minor:52000,refund_verified_minor:52000,fiscal_receipt_state:"NOT_VERIFIED",media_entry_state:"PAID_SERVICE_NOT_CONFIGURED"};
 const path="/v1/live-events/me/purchases/"+identity,seen:string[]=[];
 const got=await readNativeLivePurchaseDetail(session,identity,identity,()=>true,async(url,init)=>{
  const actual=new URL(String(url)).pathname;seen.push(actual);assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  if(actual==="/v1/client/personal")return reply(personal());
  assert.equal(actual,path);assert.equal(new Headers(init?.headers).get("X-Live-Identity"),identity);assert.equal(init?.cache,"no-store");assert.ok(!init?.method||init.method==="GET");
  return reply(detail);
 });
 assert.equal(got.refund_verified_minor,52000);assert.equal(got.current_reservation,false);assert.deepEqual(seen,["/v1/client/personal",path,"/v1/client/personal"]);
 const recoveredPaths:string[]=[];
 const recovered=await readNativeEntitlementView(session,identity,"live-event-purchases",other,{purchaseHoldID:identity},()=>true,async(url)=>{
  const path=new URL(String(url)).pathname;recoveredPaths.push(path);
  if(path==="/v1/client/personal")return reply(personal());
  if(path==="/v1/live-events/me/purchases")return reply(null,503);
  assert.equal(path,"/v1/live-events/me/purchases/"+identity);return reply(detail);
 });
 assert.equal(recovered.kind,"live-event-purchase-detail");
 if(recovered.kind==="live-event-purchase-detail")assert.equal(recovered.detail.refund_verified_minor,52000);
 assert.equal(nativeEntitlementFreshMS(recovered),5000);
 assert.deepEqual(recoveredPaths,["/v1/client/personal",path,"/v1/client/personal"]);
 await assert.rejects(readNativeEntitlementView(session,identity,"subscriptions","",{purchaseHoldID:identity},()=>true,async()=>assert.fail("wrong scope request")),/SCOPE_INVALID/);
 let reads=0;
 await assert.rejects(readNativeLivePurchaseDetail(session,identity,identity,()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal(++reads===1?identity:other):detail)),/SESSION_CHANGED/);
 await assert.rejects(readNativeLivePurchaseDetail(session,identity,identity,()=>true,async url=>String(url).includes("/v1/client/personal")?reply(personal()):reply(null,404)),/UNAVAILABLE/);
 await assert.rejects(readNativeLivePurchaseDetail(session,identity,"../foreign",()=>true,async()=>assert.fail("invalid path requested")),/LIVE_PURCHASE_INVALID/);
});

test("native exact subscription timeline never returns a stale owner, foreign cursor or unproven history",async()=>{
 const {readNativeSubscriptionObservationPage}=await import("./native-subscription-observation-page.ts");
 const page={identity_id:identity,entitlement_id:other,access_state:"REVOKED",observed_at:timestamp,items:[{event_id:identity,occurred_at:timestamp,state_after:"REVOKED",current:true}]};
 const paths:string[]=[];
 const got=await readNativeSubscriptionObservationPage(session,identity,other,"",()=>true,async(url,init)=>{
  const path=new URL(String(url)).pathname;paths.push(path);
  if(path==="/v1/client/personal")return reply(personal());
  assert.equal(new Headers(init?.headers).get("X-Subscription-Identity"),identity);assert.equal(init?.cache,"no-store");
  return reply(page);
 });
 assert.equal(got.entitlement_id,other);assert.deepEqual(paths,["/v1/client/personal","/v1/finance/subscriptions/"+other+"/observations","/v1/client/personal"]);
 let calls=0;
 await assert.rejects(readNativeSubscriptionObservationPage(session,identity,other,"",()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal(++calls===1?identity:other):page)),/SESSION_CHANGED/);
 await assert.rejects(readNativeSubscriptionObservationPage(session,identity,other,"",()=>true,async url=>String(url).includes("/v1/client/personal")?reply(personal()):reply(null,404)),/UNAVAILABLE/);
 await assert.rejects(readNativeSubscriptionObservationPage(session,identity,other,identity,()=>true,async url=>reply(String(url).includes("/v1/client/personal")?personal():page)),/INVALID/);
});


test("native opened subscription history survives ordinary list movement and recovers exact older page",async()=>{
 const selectedID=other,cursor="00000000-0000-4000-8000-000000000003";
 const observation=(event_id:string,state_after:"HOLD"|"GRACE",current:boolean)=>({event_id,occurred_at:timestamp,state_after,current});
 const recent=Array.from({length:10},(_,i)=>observation(i===9?cursor:`00000000-0000-4000-8000-${String(10+i).padStart(12,"0")}`,"HOLD",i===0));
 const detail={identity_id:identity,entitlement_id:selectedID,access_state:"HOLD",observed_at:timestamp,items:recent,next_cursor:cursor};
 const historical={...detail,items:[observation(identity,"GRACE",false)],next_cursor:undefined};
 const selected={...sub.items[0],entitlement_id:selectedID,management:{...sub.items[0].management,entitlement_id:selectedID},provider_observed_at:timestamp,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_HOLD",state:"TRANSPORT_NOT_CONFIGURED",created_at:timestamp},observation_history:{items:recent,truncated:true}};
 const listRow=(id:string)=>({...sub.items[0],entitlement_id:id,management:{...sub.items[0].management,entitlement_id:id}});
 const earlier=Array.from({length:19},(_,i)=>listRow(`00000000-0000-4000-8000-${String(100+i).padStart(12,"0")}`));
 const before=[...earlier,selected],afterMove=[listRow(identity),...earlier];
 let moved=false;const paths:string[]=[];
 const send:typeof fetch=async(url,init)=>{
  const path=new URL(String(url));paths.push(path.pathname+path.search);
  assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  assert.equal(init?.cache,"no-store");assert.ok(!init?.method||init.method==="GET");
  if(path.pathname==="/v1/client/personal")return reply(personal());
  if(path.pathname==="/v1/finance/subscriptions"){const items=moved?afterMove:before;return reply({...sub,items,next_cursor:items.at(-1)?.entitlement_id});}
  assert.equal(path.pathname,"/v1/finance/subscriptions/"+selectedID+"/observations");
  assert.equal(new Headers(init?.headers).get("X-Subscription-Identity"),identity);
  return reply(path.searchParams.get("after")===cursor?historical:detail);
 };
 const list=()=>readNativeEntitlementView(session,identity,"subscriptions","",null,()=>true,send);
 const load=(after:string)=>readNativeEntitlementView(session,identity,"subscriptions","",{entitlementID:selectedID,after},()=>true,send);
 const first=await list();assert.equal(first.kind,"subscriptions");
 if(first.kind!=="subscriptions")throw Error("wrong initial view");
 assert.equal(first.page.items.at(-1)?.entitlement_id,selectedID);
 const opened=await load("");assert.equal(opened.kind,"subscription-observations");assert.equal(nativeEntitlementFreshMS(opened),5000);
 moved=true;paths.length=0;
 const next=await load(cursor);
 assert.equal(next.kind,"subscription-observations");
 if(next.kind!=="subscription-observations")throw Error("wrong detail view");
 assert.equal(next.page.entitlement_id,selectedID);assert.equal(next.page.items[0].state_after,"GRACE");
 assert.deepEqual(paths,["/v1/client/personal","/v1/finance/subscriptions/"+selectedID+"/observations?limit=10&after="+cursor,"/v1/client/personal"]);
 const reopened=await load(cursor);assert.deepEqual(reopened,next);
 const returned=await list();assert.equal(returned.kind,"subscriptions");
 if(returned.kind!=="subscriptions")throw Error("wrong returned view");
 assert.equal(returned.page.items[0].entitlement_id,identity);
});

test("native history cancels only the exact signed upcoming free registration and reconciles lost ACK",async()=>{
 const {cancelNativeFreeRegistrationFromHistory}=await import("./native-purchased-entitlements.ts");
 const {freeLiveMayCancel}=await import("../../../packages/contracts/src/free-live-registration-history.ts");
 const stamp="2030-01-01T10:00:00.123456Z",newer="2030-01-01T10:00:00.123457Z";
 const selected={id:identity,event_id:other,title:"Мероприятие",starts_at:"2035-01-01T11:00:00Z",ends_at:"2035-01-01T12:00:00Z",registered_at:stamp,event_state:"PUBLISHED" as const,registration_state:"REGISTERED" as const};
 assert.equal(freeLiveMayCancel(selected,Date.parse(selected.starts_at)-1),true);
 assert.equal(freeLiveMayCancel(selected,Date.parse(selected.starts_at)),false);
 for(const state of ["LIVE","COMPLETED","CANCELLED"] as const)assert.equal(freeLiveMayCancel({...selected,event_state:state}),false);
 assert.equal(freeLiveMayCancel({...selected,registration_state:"CANCELLED"}),false);
 const scenarios=["success","new-history","new-scope","old-read","old-write","foreign","elapsed","stale-view","unconfirmed"] as const;
 for(const scenario of scenarios){
  let posts=0,historyReads=0,registrationReads=0,active=true;
  const input=scenario==="elapsed"?{...selected,starts_at:"2020-01-01T11:00:00Z"}:selected;
  const send:typeof fetch=async(url,init)=>{
   const path=new URL(String(url)).pathname;
   assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
   if(path==="/v1/client/personal"){
    return reply(personal(scenario==="foreign"?other:identity));
   }
   if(path==="/v1/live-events/me/registrations"){
    historyReads++;
    const row={...selected,registered_at:scenario==="new-history"?newer:stamp,registration_state:posts&&scenario!=="unconfirmed"?"CANCELLED":"REGISTERED"};
    return reply({identity_id:identity,observed_at:timestamp,items:[row]});
   }
   if(path==="/v1/live-events/"+other+"/registration"){
    registrationReads++;
    if(scenario==="stale-view"){active=false;}
    return Response.json({id:identity,event_id:other,identity_id:identity,state:posts?"CANCELLED":"REGISTERED",registered_at:scenario==="new-scope"?newer:stamp,event_state:"PUBLISHED"},{headers:{"X-Live-Registration-Conditional":scenario==="old-read"?"":"v1"}});
   }
   assert.equal(path,"/v1/live-events/"+other+"/unregister/conditional-v1");
   assert.equal(init?.method,"POST");assert.equal(new Headers(init?.headers).get("X-Live-Registration"),identity);
   assert.equal(new Headers(init?.headers).get("X-Live-Registered-At"),stamp);
   assert.equal(new Headers(init?.headers).get("X-Live-Identity"),identity);
   posts++;
   if(scenario==="old-write")return new Response(null,{status:404});
   throw Error("synthetic lost successful acknowledgement");
  };
  const action=cancelNativeFreeRegistrationFromHistory(session,identity,"",input,()=>active,send);
  if(scenario==="success"){
   const confirmed=await action;
   assert.equal(posts,1);assert.equal(historyReads,2);assert.equal(registrationReads,3);
   assert.equal(confirmed.page.items[0].registration_state,"CANCELLED");
  }else{
   const expected={
    "new-history":/LIVE_FREE_HISTORY_CHANGED/,"new-scope":/LIVE_FREE_HISTORY_CHANGED/,
    "old-read":/LIVE_REGISTRATION_CONDITIONAL_UNAVAILABLE/,"old-write":/LIVE_REGISTRATION_UNAVAILABLE/,
    foreign:/ENTITLEMENT_SESSION_CHANGED/,elapsed:/LIVE_FREE_HISTORY_CHANGED/,
    "stale-view":/LIVE_REGISTRATION_SESSION_CHANGED/,"unconfirmed":/LIVE_FREE_HISTORY_UNCONFIRMED/
   };
   await assert.rejects(action,expected[scenario],scenario);
   assert.equal(posts,["old-write","unconfirmed"].includes(scenario)?1:0,scenario);
  }
 }
});
