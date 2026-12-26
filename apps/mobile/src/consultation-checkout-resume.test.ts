import test from "node:test";
import assert from "node:assert/strict";
import {isResumableConsultationOrder,matchesConsultationResumeOption,matchesConsultationCheckoutResult} from "../../../packages/contracts/src/consultation-checkout-resume.ts";
import {requireOwnedOrderForBooking} from "../../../packages/contracts/src/booking-status.ts";
import type {OrderStatus} from "../../../packages/contracts/src/generated/apgic-v1.ts";
const hold={id:"00000000-0000-4000-8000-000000000001",booking_id:"00000000-0000-4000-8000-000000000002",booking_state:"PENDING_PAYMENT",expires_at:"2099-01-01T00:00:00Z"};
const order:OrderStatus={order_id:"00000000-0000-4000-8000-000000000003",booking_id:hold.booking_id,booking_state:"PENDING_PAYMENT",payment_state:"PENDING_PROVIDER",payment_attempt_state:"CREATED",amount_minor:190000,currency:"RUB",provider_id:"TBANK",payment_method:"BANK_CARD"};
const option={resume_created:true,resume_order_id:order.order_id,method_code:"BANK_CARD",amount_minor:190000,currency:"RUB",execution_owner:"EXTERNAL_PROVIDER",apgic_accepts_funds:false};
test("both clients require exact canonical CREATED order and immutable quote",()=>{
 assert.ok(isResumableConsultationOrder(hold,requireOwnedOrderForBooking(order,hold.booking_id)));
 assert.ok(matchesConsultationResumeOption(hold,order,option));
 for(const state of ["SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS",undefined] as const)assert.equal(isResumableConsultationOrder(hold,{...order,payment_attempt_state:state}),false);
 for(const wrong of [{...option,resume_order_id:hold.id},{...option,amount_minor:190001},{...option,currency:"USD"},{...option,resume_created:false},{...option,apgic_accepts_funds:true}])assert.equal(matchesConsultationResumeOption(hold,order,wrong),false);
 assert.equal(isResumableConsultationOrder({...hold,expires_at:"2000-01-01T00:00:00Z"},order),false);
 assert.equal(isResumableConsultationOrder(hold,{...order,booking_id:hold.id}),false);
 assert.throws(()=>requireOwnedOrderForBooking({...order,payment_attempt_state:"UNKNOWN"},hold.booking_id),/ORDER_STATUS_INVALID/);
});
test("bank redirect is never authorized for a different order or quote",()=>{
 const result={hold_id:hold.id,booking_id:hold.booking_id,order_id:order.order_id,amount_minor:190000,currency:"RUB",method_code:"BANK_CARD",execution_owner:"EXTERNAL_PROVIDER",apgic_accepts_funds:false,provider_id:"TBANK"};
 assert.ok(matchesConsultationCheckoutResult(hold,option,result));
 for(const invalid of [{...result,order_id:hold.id},{...result,booking_id:hold.id},{...result,amount_minor:190001},{...result,provider_id:"FOREIGN"}])assert.equal(matchesConsultationCheckoutResult(hold,option,invalid),false);
});
