import {test} from "node:test";
import {strict as assert} from "node:assert";
import type {LiveEventPurchaseItem} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {livePurchaseDetailsLabel,livePurchaseDetailsPath} from "../../../packages/contracts/src/live-event-purchase-history.ts";

const id="00000000-0000-4000-8000-000000000001";
const item:LiveEventPurchaseItem={id,event_id:id,product_id:id,title:"Тестовое мероприятие",price_minor:10000,currency:"RUB",
 state:"CONSUMED",expires_at:"2026-12-26T13:00:00Z",starts_at:"2026-12-26T13:00:00Z",event_state:"PUBLISHED",
 payment_status:"CAPTURED",refund_status:"NONE",registration_state:"REGISTERED",payment_verified:true,payment_available:false};
const active="Открыть мероприятие",historical="Проверить статус мероприятия и возврата";
test("paid purchase navigation distinguishes active registration and unconfirmed reserved seat from historical refund status",()=>{
 for(const value of [item,{...item,state:"ACTIVE",payment_status:"NOT_STARTED",registration_state:"NONE",payment_verified:false},
  {...item,refund_status:"FAILED_TERMINAL"}] satisfies LiveEventPurchaseItem[]){
  assert.equal(livePurchaseDetailsPath(value),"/live-events/"+id);
  assert.equal(livePurchaseDetailsLabel(value),active);
 }
 for(const value of [{...item,event_state:"CANCELLED",refund_status:"REQUESTED",payment_verified:false},
  {...item,event_state:"CANCELLED",state:"CANCELLED",registration_state:"CANCELLED",refund_status:"SUCCEEDED",payment_verified:false},
  {...item,registration_state:"CANCELLED",refund_status:"SUCCEEDED",payment_verified:false},
  {...item,refund_status:"AMBIGUOUS",payment_verified:false}] satisfies LiveEventPurchaseItem[]){
  assert.equal(livePurchaseDetailsPath(value),"/live-events/"+id);
  assert.equal(livePurchaseDetailsLabel(value),historical);
 }
 assert.equal(livePurchaseDetailsPath({...item,event_state:"DRAFT"}),undefined);
});
