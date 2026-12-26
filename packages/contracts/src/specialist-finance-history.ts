import type {SpecialistFinanceHistory,SpecialistFinanceHistoryItem} from "./generated/apgic-v1";
import {requireFinanceOrderStatus} from "./finance-order-status.ts";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const timestamp=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
const paymentStates=["NOT_STARTED","CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"];
const refundStates=["NOT_REQUESTED","REQUESTED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"];
const invalid=()=>new Error("FINANCE_HISTORY_INVALID");

export function requireSpecialistFinanceHistory(raw:unknown,limit:number):SpecialistFinanceHistory {
  if(!raw||typeof raw!=="object")throw invalid();
  const data=raw as Partial<SpecialistFinanceHistory>;
  if(data.scope!=="SPECIALIST_CONSULTATIONS"||!timestamp(data.observed_at)||!Array.isArray(data.items)||data.items.length>limit)throw invalid();
  const ids=new Set<string>();
  for(const item of data.items as SpecialistFinanceHistoryItem[]){
    const id=item?.status?.order_id;
    if(typeof id!=="string"||!uuid.test(id)||ids.has(id))throw invalid();
    ids.add(id);
    const status=requireFinanceOrderStatus(item.status,id);
    if(typeof item.order_commission_policy!=="string"||!item.order_commission_policy||typeof item.order_commission_minor!=="string"
       ||!/^\d{1,20}$/.test(item.order_commission_minor)||BigInt(item.order_commission_minor)>BigInt(status.total_amount_minor)
       ||!timestamp(item.order_snapshot_at)||!paymentStates.includes(item.payment_state)||!refundStates.includes(item.refund_state)
       ||(item.payment_captured_at!==undefined&&!timestamp(item.payment_captured_at))
       ||typeof item.confirmed_refund_minor!=="string"||!/^\d{1,20}$/.test(item.confirmed_refund_minor)
       ||BigInt(item.confirmed_refund_minor)>BigInt(status.total_amount_minor)
       ||(BigInt(item.confirmed_refund_minor)>0n&&!item.payment_captured_at))throw invalid();
  }
  if(data.next_cursor!==undefined&&(!uuid.test(data.next_cursor)||data.items.length!==limit||data.next_cursor!==data.items.at(-1)?.status.order_id))throw invalid();
  return data as SpecialistFinanceHistory;
}
