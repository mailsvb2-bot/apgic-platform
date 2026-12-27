import {test} from "node:test";
import {strict as assert} from "node:assert";
import type {LiveEventPurchaseItem} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {livePurchaseDetailsLabel,livePurchaseDetailsPath,requireLivePurchaseDetail,livePurchaseDetailLines} from "../../../packages/contracts/src/live-event-purchase-history.ts";

const id="00000000-0000-4000-8000-000000000001",event="00000000-0000-4000-8000-000000000002";
const item:LiveEventPurchaseItem={id,event_id:event,product_id:id,title:"Тестовое мероприятие",price_minor:10000,currency:"RUB",
 state:"CONSUMED",expires_at:"2026-12-26T13:00:00Z",starts_at:"2026-12-26T13:00:00Z",event_state:"PUBLISHED",
 payment_status:"CAPTURED",refund_status:"NONE",registration_state:"REGISTERED",payment_verified:true,payment_available:false};
const active="Открыть исходный резерв",historical="Проверить исходный резерв и возврат";
test("paid purchase navigation distinguishes active registration and unconfirmed reserved seat from historical refund status",()=>{
 for(const value of [item,{...item,state:"ACTIVE",payment_status:"NOT_STARTED",registration_state:"NONE",payment_verified:false}] satisfies LiveEventPurchaseItem[]){
  assert.equal(livePurchaseDetailsPath(value),"/live-events/purchases/"+id);
  assert.equal(livePurchaseDetailsLabel(value),active);
 }
 for(const value of [{...item,event_state:"CANCELLED",refund_status:"REQUESTED",payment_verified:false},
  {...item,event_state:"CANCELLED",state:"CANCELLED",registration_state:"CANCELLED",refund_status:"SUCCEEDED",payment_verified:false},
  {...item,registration_state:"CANCELLED",refund_status:"SUCCEEDED",payment_verified:false},
  {...item,refund_status:"AMBIGUOUS",payment_verified:false}] satisfies LiveEventPurchaseItem[]){
  assert.equal(livePurchaseDetailsPath(value),"/live-events/purchases/"+id);
  assert.equal(livePurchaseDetailsLabel(value),historical);
 }
 assert.equal(livePurchaseDetailsPath({...item,event_state:"DRAFT"}),"/live-events/purchases/"+id);
});

test("exact paid detail rejects stale owner and mismatched evidence",()=>{
 const detail={identity_id:id,observed_at:item.starts_at,item,hold_created_at:item.starts_at,current_reservation:true,order_id:id,order_recorded_at:item.starts_at,captured_amount_minor:10000,registration_id:id,fiscal_receipt_state:"NOT_VERIFIED",media_entry_state:"PAID_SERVICE_NOT_CONFIGURED"};
 const own=requireLivePurchaseDetail(detail,id,id);
 assert.ok(livePurchaseDetailLines(own).includes("Фискальный чек не подтверждён."));
 for(const wrong of [{...detail,identity_id:event},{...detail,item:{...item,id:event}},{...detail,captured_amount_minor:10001},{...detail,refund_verified_minor:10000},{...detail,registration_id:undefined},{...detail,media_entry_state:"READY"},{...detail,order_recorded_at:undefined}])assert.throws(()=>requireLivePurchaseDetail(wrong,id,id));
 assert.throws(()=>requireLivePurchaseDetail(detail,event,id));
 assert.throws(()=>requireLivePurchaseDetail(detail,id,event));
});
