import {test} from "node:test";
import {strict as assert} from "node:assert";
import {requireSpecialistFinanceHistory} from "../../../packages/contracts/src/specialist-finance-history.ts";

const id="00000000-0000-4000-8000-000000000001";
const timestamp="2026-12-25T13:00:00Z";
const status={order_id:id,currency:"RUB",total_amount_minor:20000,settlement_status:"NOT_INSTRUCTED",payout_status:"NOT_ELIGIBLE",reconciliation_outcome:"NOT_RECONCILED",discrepancy_status:"NONE",disputed_amount_minor:0,revenue_assurance:"BLOCK",revenue_reason_code:"PENDING",execution_owner:"EXTERNAL_PROVIDER"};
const item={status,order_snapshot_at:timestamp,order_commission_minor:"2000",order_commission_policy:"ci-v1",payment_state:"SENT",refund_state:"NOT_REQUESTED",confirmed_refund_minor:"0"};
const page={identity_id:id,scope:"SPECIALIST_CONSULTATIONS",observed_at:timestamp,items:[item],next_cursor:id};
test("finance history preserves local payment and missing provider evidence",()=>{
  assert.equal(requireSpecialistFinanceHistory(page,1).items[0].payment_captured_at,undefined);
  assert.equal(requireSpecialistFinanceHistory({...page,items:[],next_cursor:undefined},20).items.length,0);
});
test("rejects foreign/malformed cursor, repeated order and contradictory provider evidence",()=>{
  for(const candidate of [
    {...page,next_cursor:"00000000-0000-4000-8000-000000000002"},
    {...page,items:[item,item]},
    {...page,items:[{...item,confirmed_refund_minor:"20001"}]},
    {...page,items:[{...item,confirmed_refund_minor:"1"}]},
    {...page,items:[{...item,status:{...status,payout_status:"PROVIDER_PAID_OUT"}}]},
    {...page,items:[{...item,status:{...status,total_amount_minor:Number.MAX_SAFE_INTEGER+1}}]},
  ])assert.throws(()=>requireSpecialistFinanceHistory(candidate,1));
});
