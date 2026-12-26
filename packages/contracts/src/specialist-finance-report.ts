import type {SpecialistFinanceReport} from "./generated/apgic-v1.ts";
import {requireSpecialistFinanceHistory} from "./specialist-finance-history.ts";

export const specialistFinanceReportMaxRows=100;
const day=86_400_000;
const invalid=()=>new Error("FINANCE_REPORT_INVALID");
const dayMS=(value:string)=>{
 if(!/^\d{4}-\d{2}-\d{2}$/.test(value))throw invalid();
 const ms=Date.parse(value+"T00:00:00Z");
 if(!Number.isFinite(ms)||new Date(ms).toISOString().slice(0,10)!==value)throw invalid();
 return ms;
};
export function specialistFinanceReportPeriod(from:string,until:string){
 const start=dayMS(from),end=dayMS(until);
 if(from<"1900-01-01"||from>"2199-12-31"||until>"2200-12-31"||end<=start||end-start>366*day)throw invalid();
 return {start,end};
}
export function defaultSpecialistFinanceReportPeriod(now=Date.now()){
 const end=new Date(now);end.setUTCHours(0,0,0,0);end.setUTCDate(end.getUTCDate()+1);
 return {from:new Date(end.getTime()-30*day).toISOString().slice(0,10),until:end.toISOString().slice(0,10)};
}
export function specialistFinanceReportPath(from:string,until:string){
 specialistFinanceReportPeriod(from,until);
 return "/v1/finance/specialist/report?"+new URLSearchParams({from,until});
}
export function requireSpecialistFinanceReport(raw:unknown,identity:string,from:string,until:string):SpecialistFinanceReport{
 const {start,end}=specialistFinanceReportPeriod(from,until);
 const report=raw as Partial<SpecialistFinanceReport>&{next_cursor?:unknown};
 if(!report||report.from_date!==from||report.until_date!==until||report.next_cursor!==undefined)throw invalid();
 const page=requireSpecialistFinanceHistory(report,specialistFinanceReportMaxRows,identity);
 let previous=Infinity;
 for(const item of page.items){
  const at=Date.parse(item.order_snapshot_at);
  // JavaScript dates truncate sub-millisecond PostgreSQL precision.
  // The canonical server breaks exact ties by ID; do not reject distinct
  // sub-millisecond observations just because the browser rounds them.
  if(at<start||at>=end||at>previous)throw invalid();
  previous=at;
 }
 return report as SpecialistFinanceReport;
}
// The report is one snapshot and explicit UTC period, not a balance, a bank
// statement or a fiscal receipt. Unconfirmed optional amounts/dates stay blank.
// All CSV cells are quoted and escaped; spreadsheet formulas cannot run.
function csvCell(value:string|number|undefined){
 let str=value===undefined?"":String(value);
 if(/^[\s\uFEFF\u200B-\u200F]*[=+\-@]/u.test(str)||/^[\t\r\n]/.test(str))str="'"+str;
 return '"'+str.replace(/"/g,'""')+'"';
}
const columns=["scope","from_utc_inclusive","until_utc_exclusive","observed_at","order_id","order_snapshot_at","currency","order_amount_minor","contract_commission_minor","contract_commission_policy","payment_attempt_state","canonical_capture_at","confirmed_refund_minor","refund_state","settlement_state","settlement_confirmed_at","settlement_commission_minor","calculated_beneficiary_minor","payout_state","provider_confirmed_payout_minor","payout_confirmed_at","payout_reason_code","reconciliation_outcome","discrepancy_status","execution_owner","fiscal_receipt_status"];
export function specialistFinanceReportCSV(input:SpecialistFinanceReport):string{
 const report=requireSpecialistFinanceReport(input,input.identity_id,input.from_date,input.until_date);
 const rows=report.items.map(item=>{
  const s=item.status;
  return [report.scope,report.from_date,report.until_date,report.observed_at,s.order_id,item.order_snapshot_at,s.currency,s.total_amount_minor,item.order_commission_minor,item.order_commission_policy,item.payment_state,item.payment_captured_at,item.confirmed_refund_minor,item.refund_state,s.settlement_status,item.settlement_confirmed_at,s.platform_fee_minor,s.beneficiary_amount_minor,s.payout_status,s.payout_status==="PROVIDER_PAID_OUT"?s.beneficiary_amount_minor:undefined,item.payout_confirmed_at,s.payout_reason_code,s.reconciliation_outcome,s.discrepancy_status,s.execution_owner,"NOT_CONFIRMED"];
 });
 return "\uFEFF"+[columns,...rows].map(row=>row.map(csvCell).join(",")).join("\r\n")+"\r\n";
}
export function specialistFinanceReportFilename(from:string,until:string){
 specialistFinanceReportPeriod(from,until);
 return "apgic-consultations-"+from+"-"+until+".csv";
}
