import test from "node:test";
import assert from "node:assert/strict";
import {readNativeSpecialistFinanceHistory} from "./native-specialist-finance-history.ts";
import {specialistFinanceHistoryPath,requireSpecialistFinanceHistory,specialistFinanceHistoryLines} from "../../../packages/contracts/src/specialist-finance-history.ts";
const identity="00000000-0000-4000-8000-000000000001",foreign="00000000-0000-4000-8000-000000000002",order="00000000-0000-4000-8000-000000000003";
const timestamp="2026-12-25T13:00:00Z",paid="2026-12-25T14:00:00Z";
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic"};
const profile={identity_id:identity,as_of:timestamp,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const item={status:{order_id:order,currency:"RUB",total_amount_minor:20000,platform_fee_minor:2000,beneficiary_amount_minor:18000,commission_policy_version:"policy-v1",settlement_status:"PROVIDER_SETTLED",payout_status:"PROVIDER_PAID_OUT",reconciliation_outcome:"NOT_RECONCILED",discrepancy_status:"NONE",disputed_amount_minor:0,revenue_assurance:"BLOCK",revenue_reason_code:"PENDING",execution_owner:"EXTERNAL_PROVIDER"},order_snapshot_at:timestamp,order_commission_minor:"2000",order_commission_policy:"policy-v1",payment_state:"SUCCEEDED",payment_captured_at:timestamp,refund_state:"NOT_REQUESTED",confirmed_refund_minor:"0",settlement_confirmed_at:timestamp,payout_confirmed_at:paid};
const history={identity_id:identity,scope:"SPECIALIST_CONSULTATIONS",observed_at:paid,items:[item]};
const response=(x:unknown,status=200)=>new Response(JSON.stringify(x),{status});
test("native reads exact signed seller scope before and after the canonical finance history",async()=>{
 const calls:string[]=[];
 const page=await readNativeSpecialistFinanceHistory(session,identity,"",()=>true,async(url,init)=>{
  calls.push(String(url));assert.equal(init?.cache,"no-store");assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  return response(String(url).endsWith("/personal")?profile:history);
 });
 assert.deepEqual(calls,["/v1/client/personal",specialistFinanceHistoryPath(),"/v1/client/personal"].map(path=>session.baseURL+path));
 const lines=specialistFinanceHistoryLines(page.items[0],value=>value);
 assert.ok(lines.some(([label,text])=>label==="Выплата"&&text.includes(paid)));
 assert.ok(lines.some(([label,text])=>label==="Фискальный чек"&&text.includes("Не подтверждён")));
});
test("native rejects account switch, foreign page and unconfirmed payout date",async()=>{
 let scopes=0;
 await assert.rejects(readNativeSpecialistFinanceHistory(session,identity,"",()=>true,async(url)=>response(String(url).endsWith("/personal")?{...profile,identity_id:++scopes===1?identity:foreign}:history)),/PERSONAL_SESSION_CHANGED/);
 await assert.rejects(readNativeSpecialistFinanceHistory(session,identity,"",()=>true,async(url)=>response(String(url).endsWith("/personal")?profile:{...history,identity_id:foreign})),/FINANCE_HISTORY_INVALID/);
 for(const malformed of [{...item,payout_confirmed_at:undefined},{...item,status:{...item.status,payout_status:"BLOCKED",payout_reason_code:"PAYOUT_BANK_FINAL_STATUS_CONFLICT"}},{...item,payout_confirmed_at:"invalid-date"}])assert.throws(()=>requireSpecialistFinanceHistory({...history,items:[malformed]},20,identity),/FINANCE_HISTORY_INVALID/);
});
test("native rejects revoked or unavailable sessions and stale response",async()=>{
 for(const status of [401,403,503])await assert.rejects(readNativeSpecialistFinanceHistory(session,identity,"",()=>true,async(url)=>String(url).endsWith("/personal")?response(profile):response({},status)),/PERSONAL_SCOPE_SESSION_LOST|FINANCE_HISTORY_UNAVAILABLE/);
 let current=true;
 await assert.rejects(readNativeSpecialistFinanceHistory(session,identity,"",()=>current,async(url)=>{if(String(url).endsWith("/personal"))return response(profile);current=false;return response(history);}),/PERSONAL_SESSION_CHANGED/);
 assert.throws(()=>specialistFinanceHistoryPath("../orders"));
});

test("finance notice is a private internal evidence projection, not delivery or payout authority",()=>{
 const settledNotice={notice_id:"00000000-0000-4000-8000-000000000004",purpose:"FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST",created_at:paid,delivery_status:"TRANSPORT_NOT_CONFIGURED"};
 const payoutNotice={notice_id:"00000000-0000-4000-8000-000000000005",purpose:"FINANCE_PAYOUT_CONFIRMED_SPECIALIST",created_at:paid,delivery_status:"TRANSPORT_NOT_CONFIGURED"};
 const reviewNotice={notice_id:"00000000-0000-4000-8000-000000000006",purpose:"FINANCE_PAYOUT_REVIEW_SPECIALIST",created_at:paid,delivery_status:"TRANSPORT_NOT_CONFIGURED"};
 const withNotices={...item,notices:[settledNotice,payoutNotice]};
 const page=requireSpecialistFinanceHistory({...history,items:[withNotices]},20,identity);
 assert.ok(specialistFinanceHistoryLines(page.items[0],value=>value).some(([label,value])=>label==="Выплата подтверждена провайдером"&&value.includes("Внешняя доставка не подключена")));
 const blocked={...item,status:{...item.status,payout_status:"BLOCKED",payout_reason_code:"PAYOUT_BANK_FINAL_STATUS_CONFLICT"},payout_confirmed_at:undefined,notices:[settledNotice,reviewNotice]};
 assert.ok(specialistFinanceHistoryLines(requireSpecialistFinanceHistory({...history,items:[blocked]},20,identity).items[0],v=>v).some(([label])=>label.includes("требуется сверка")));
 for(const malformed of [
  {...blocked,notices:[payoutNotice]},{...withNotices,notices:[reviewNotice]},{...withNotices,notices:[payoutNotice,payoutNotice]},
  {...withNotices,notices:[{...settledNotice,delivery_status:"DELIVERED"}]}
 ])assert.throws(()=>requireSpecialistFinanceHistory({...history,items:[malformed]},20,identity),/FINANCE_HISTORY_INVALID/);
});
