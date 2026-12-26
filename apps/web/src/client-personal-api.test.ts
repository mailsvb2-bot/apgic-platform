import assert from "node:assert/strict";
import test from "node:test";
import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal.ts";

const view={
  identity_id:"123e4567-e89b-42d3-a456-426614174000",
  as_of:"2026-10-12T09:00:00Z",
  preferences:{display_name:"Анна",locale:"ru",time_zone:"Europe/Moscow"},
  upcoming:[{booking_id:"123e4567-e89b-42d3-a456-426614174001",state:"CONFIRMED",starts_at:"2026-10-15T09:00:00Z",ends_at:"2026-10-15T10:00:00Z",specialist_name:"Специалист",specialist_profession:"PSYCHOLOGIST"}],
  history:[],requests:[],
};
test("web client personal accepts canonical owner view without raw content",()=>{
  const parsed=parseClientPersonalView(view);
  assert.equal(parsed.upcoming[0].state,"CONFIRMED");
  assert.equal("transcript" in parsed,false);
});
test("web rejects forged consultation completion states and invalid timestamps",()=>{
  assert.throws(()=>parseClientPersonalView({...view,upcoming:[{...view.upcoming[0],consultation_state:"FAKE_COMPLETED"}]}),/PERSONAL_RESPONSE_INVALID/);
  assert.throws(()=>parseClientPersonalView({...view,upcoming:[{...view.upcoming[0],starts_at:"yesterday"}]}),/PERSONAL_RESPONSE_INVALID/);
});

test("commercial history requires real order and rejects fabricated confirmed payments and refunds", async()=>{
  const {consultationPurchaseSummary}=await import("../../../packages/contracts/src/client-personal.ts");
  const order={...view.upcoming[0],order_id:"123e4567-e89b-42d3-a456-426614174002"};
  const purchase={amount_minor:190000,currency:"RUB",attempt_state:"SUCCEEDED",payment_verified:true,refund_state:"NOT_REQUESTED",requires_reconciliation:false};
  const read=(candidate:unknown)=>parseClientPersonalView({...view,upcoming:[candidate]});
  const valid=read({...order,consultation_purchase:purchase}).upcoming[0].consultation_purchase!;
  assert.match(consultationPurchaseSummary(valid).join(" "),/Оплата подтверждена/);
  assert.throws(()=>read({...view.upcoming[0],consultation_purchase:purchase}),/INVALID/);
  assert.throws(()=>read({...order,consultation_purchase:{...purchase,attempt_state:"PENDING"}}),/INVALID/);
  assert.throws(()=>read({...order,consultation_purchase:{...purchase,refund_state:"SUCCEEDED",refund_verified_minor:190001}}),/INVALID/);
  assert.throws(()=>read({...order,consultation_purchase:{...purchase,refund_state:"SUCCEEDED"}}),/INVALID/);
  const pending=read({...order,consultation_purchase:{...purchase,payment_verified:false,attempt_state:"PENDING"}}).upcoming[0].consultation_purchase!;
  assert.match(consultationPurchaseSummary(pending).join(" "),/Ожидается подтверждение оплаты/);
  const refund=read({...order,consultation_purchase:{...purchase,refund_state:"REQUESTED"}}).upcoming[0].consultation_purchase!;
  assert.match(consultationPurchaseSummary(refund).join(" "),/исполнение не подтверждено/);
  const refunded=read({...order,consultation_purchase:{...purchase,refund_state:"SUCCEEDED",refund_verified_minor:190000}}).upcoming[0].consultation_purchase!;
  assert.match(consultationPurchaseSummary(refunded).join(" "),/Возврат подтверждён/);
  const notice=read({...order,consultation_purchase:{...purchase,refund_state:"SUCCEEDED",refund_verified_minor:190000,refund_notification_state:"INTENT_CREATED_TRANSPORT_BLOCKED"}}).upcoming[0].consultation_purchase!;
  assert.match(consultationPurchaseSummary(notice).join(" "),/внешняя доставка не подключена/);
  assert.throws(()=>read({...order,consultation_purchase:{...purchase,refund_state:"REQUESTED",refund_notification_state:"INTENT_CREATED_TRANSPORT_BLOCKED"}}),/INVALID/);
  assert.throws(()=>read({...order,consultation_purchase:{...purchase,refund_state:"SUCCEEDED",refund_verified_minor:190000,refund_notification_state:"DELIVERED"}}),/INVALID/);
});
