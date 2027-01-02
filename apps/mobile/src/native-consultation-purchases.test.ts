import test from "node:test";
import assert from "node:assert/strict";
import {readNativeConsultationPurchases,readNativeConsultationPurchaseExact} from "./native-consultation-purchases.ts";
import {consultationPurchaseMayOpen,requireConsultationPurchasePage} from "../../../packages/contracts/src/client-personal.ts";
const owner="00000000-0000-4000-8000-000000000001",order="00000000-0000-4000-8000-000000000002",booking="00000000-0000-4000-8000-000000000003",date="2026-12-27T00:00:00Z";
const row={order_id:order,booking_id:booking,order_created_at:date,starts_at:date,ends_at:date,specialist_name:"test",specialist_profession:"PSYCHOLOGIST",state:"CONFIRMED",consultation_purchase:{amount_minor:100,currency:"RUB",attempt_state:"SUCCEEDED",payment_verified:true,refund_state:"NOT_REQUESTED",requires_reconciliation:false}};
const page={identity_id:owner,observed_at:date,items:[row]};
test("native purchase read is signed, expected owner bound, no mutation",async()=>{
 const fetcher:typeof fetch=async(url,init)=>{assert.match(String(url),/\/v1\/client\/personal\/consultation-purchases\?limit=20$/);assert.equal(new Headers(init?.headers).get("X-Consultation-Purchase-Identity"),owner);assert.equal(new Headers(init?.headers).get("Cookie"),"signed=fixture");assert.equal(init?.method,"GET");assert.equal(init?.body,undefined);return Response.json(page)};
 const result=await readNativeConsultationPurchases({baseURL:"https://apgic.invalid",sessionCookie:"signed=fixture"},owner,"",()=>true,fetcher);
 assert.equal(consultationPurchaseMayOpen(result.items[0]),"ACTIVE");
 await assert.rejects(readNativeConsultationPurchases({baseURL:"https://apgic.invalid"},owner,"",()=>false,fetcher),/SESSION_CHANGED/);
});
test("rejects foreign, contradictory capture, duplicate order and malformed cursor",()=>{
 for(const bad of [{...page,identity_id:booking},{...page,items:[row,row]},{...page,items:[{...row,consultation_purchase:{...row.consultation_purchase,attempt_state:"CREATED"}}]},{...page,next_cursor:booking}])assert.throws(()=>requireConsultationPurchasePage(bad,owner));
 const pending={...row,consultation_purchase:{...row.consultation_purchase,payment_verified:false,attempt_state:"CREATED"}};
 assert.equal(consultationPurchaseMayOpen(requireConsultationPurchasePage({...page,items:[pending]},owner).items[0]),null);
});


test("exact selected purchase is signed, independent from a page and fails closed on wrong row",async()=>{
 const session={baseURL:"https://apgic.invalid",sessionCookie:"signed=fixture"};
 const send:typeof fetch=async(url,init)=>{
  assert.equal(new URL(String(url)).search,"?booking_id="+booking);
  assert.equal(new Headers(init?.headers).get("X-Consultation-Purchase-Identity"),owner);
  assert.equal(new Headers(init?.headers).get("Cookie"),"signed=fixture");
  assert.equal(init?.method,"GET");assert.equal(init?.redirect,"error");assert.equal(init?.body,undefined);
  return Response.json(page);
 };
 assert.equal((await readNativeConsultationPurchaseExact(session,owner,booking,()=>true,send))?.order_id,order);
 assert.equal(await readNativeConsultationPurchaseExact(session,owner,booking,()=>true,async()=>Response.json({...page,items:[]})),null);
 for(const bad of [{...page,items:[{...row,booking_id:order}]},{...page,next_cursor:order},{...page,items:[row,row]}]){
  await assert.rejects(readNativeConsultationPurchaseExact(session,owner,booking,()=>true,async()=>Response.json(bad)),/PAGE_INVALID/);
 }
 await assert.rejects(readNativeConsultationPurchaseExact(session,owner,booking,()=>true,async()=>new Response(null,{status:403})),/SESSION_CHANGED/);
 let current=true;
 await assert.rejects(readNativeConsultationPurchaseExact(session,owner,booking,()=>current,async()=>{current=false;return Response.json(page)}),/SESSION_CHANGED/);
});
