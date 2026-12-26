import test from "node:test";
import assert from "node:assert/strict";
import {defaultSpecialistFinanceReportPeriod,requireSpecialistFinanceReport,specialistFinanceReportCSV,specialistFinanceReportPath} from "../../../packages/contracts/src/specialist-finance-report.ts";
import {readNativeSpecialistFinanceReport} from "./native-specialist-finance-history.ts";
import type {SpecialistFinanceReport,SpecialistFinanceHistoryItem} from "../../../packages/contracts/src/generated/apgic-v1.ts";
const identity="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002",order="00000000-0000-4000-8000-000000000003";
const now="2026-12-25T13:00:00Z",from="2026-12-25",until="2026-12-26";
const item:SpecialistFinanceHistoryItem={order_snapshot_at:now,order_commission_minor:"2000",order_commission_policy:'=CMD("synthetic")',payment_state:"SUCCEEDED",payment_captured_at:now,refund_state:"NOT_REQUESTED",confirmed_refund_minor:"0",settlement_confirmed_at:now,payout_confirmed_at:now,status:{order_id:order,currency:"RUB",total_amount_minor:20000,platform_fee_minor:2000,beneficiary_amount_minor:18000,settlement_status:"PROVIDER_SETTLED",payout_status:"PROVIDER_PAID_OUT",reconciliation_outcome:"MATCHED",discrepancy_status:"NONE",disputed_amount_minor:0,revenue_assurance:"PASS",revenue_reason_code:"VERIFIED",execution_owner:"EXTERNAL_PROVIDER"}};
const report:SpecialistFinanceReport={identity_id:identity,scope:"SPECIALIST_CONSULTATIONS",observed_at:now,from_date:from,until_date:until,items:[item]};
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
const personal=(id=identity)=>({identity_id:id,as_of:now,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
const reply=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status});
test("date range is exact UTC, bounded and not a truncated page",()=>{
 assert.equal(specialistFinanceReportPath(from,until),"/v1/finance/specialist/report?from=2026-12-25&until=2026-12-26");
 assert.deepEqual(defaultSpecialistFinanceReportPeriod(Date.parse(now)),{from:"2026-11-26",until:"2026-12-26"});
 for(const invalid of [{...report,identity_id:other},{...report,from_date:"2026-12-24"},{...report,next_cursor:order},{...report,items:[item,item]},{...report,items:[{...item,order_snapshot_at:"2026-12-26T00:00:00Z"}]},{...report,items:new Array(101).fill(item)}])assert.throws(()=>requireSpecialistFinanceReport(invalid,identity,from,until));
 assert.throws(()=>specialistFinanceReportPath("2026-02-29",until));
 assert.throws(()=>specialistFinanceReportPath(from,"2028-01-01"));
});
test("CSV escapes formulas, preserves exact minor amounts; blocked payout never becomes cash",()=>{
 const csv=specialistFinanceReportCSV(report);
 assert.ok(csv.includes('"20000","2000","\'=CMD(""synthetic"")"'));
 assert.ok(csv.includes('"PROVIDER_PAID_OUT","18000","2026-12-25T13:00:00Z"'));
 assert.ok(csv.includes('"NOT_CONFIRMED"'));
 const blocked:SpecialistFinanceReport={...report,items:[{...item,payout_confirmed_at:undefined,status:{...item.status,payout_status:"BLOCKED",payout_reason_code:"PAYOUT_BANK_FINAL_STATUS_CONFLICT",reconciliation_outcome:"NOT_RECONCILED"}}]};
 assert.ok(specialistFinanceReportCSV(blocked).includes('"BLOCKED","","","PAYOUT_BANK_FINAL_STATUS_CONFLICT"'));
 assert.equal(specialistFinanceReportCSV({...report,items:[]}).split("\r\n").length,2);
});
test("native report is signed, exact owner and dates checked again before export; stale or overflow fails closed",async()=>{
 const paths:string[]=[];
 const output=await readNativeSpecialistFinanceReport(session,identity,from,until,()=>true,async(url,init)=>{
  const path=new URL(String(url)).pathname;paths.push(path);
  assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  assert.equal(init?.cache,"no-store");assert.ok(!init?.method||init.method==="GET");
  if(path==="/v1/client/personal")return reply(personal());
  assert.equal(new Headers(init?.headers).get("X-Finance-Identity"),identity);
  return reply(report);
 });
 assert.deepEqual(paths,["/v1/client/personal","/v1/finance/specialist/report","/v1/client/personal"]);
 assert.equal(output.items[0].status.order_id,order);
 let reads=0;
 await assert.rejects(readNativeSpecialistFinanceReport(session,identity,from,until,()=>true,async url=>String(url).includes("/v1/client/personal")?reply(personal(++reads===1?identity:other)):reply(report)),/SESSION_CHANGED/);
 await assert.rejects(readNativeSpecialistFinanceReport(session,identity,from,until,()=>true,async url=>String(url).includes("/v1/client/personal")?reply(personal()):reply({},409)),/REPORT_TOO_LARGE/);
 await assert.rejects(readNativeSpecialistFinanceReport(session,identity,from,until,()=>false,async()=>assert.fail("revoked request escaped")),/SESSION_CHANGED/);
});
