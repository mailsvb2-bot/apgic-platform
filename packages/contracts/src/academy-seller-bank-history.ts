// Signed, bounded Academy direct-bank seller history. Do not infer settlement,
// payout, net revenue or fiscal document from a payment or refund status.
import {bankUUID} from "./academy-bank-purchase.ts";
export type AcademySellerBankOrder={order_id:string;course_id:string;course_title:string;ordered_at:string;currency:"RUB";amount_minor:number;order_commission_minor:number;commission_policy_version:string;payment_state:string;captured_minor?:number;captured_at?:string;refund_state:string;verified_refund_minor?:number;refund_confirmed_at?:string;requires_reconciliation:boolean;fiscal_receipt_state:"NOT_VERIFIED";payout_state:"NOT_VERIFIED"};
export type AcademySellerBankHistory={identity_id:string;scope:"ACADEMY_DIRECT_BANK";observed_at:string;orders:AcademySellerBankOrder[];next_cursor?:string};
const time=(x:unknown)=>typeof x==="string"&&Number.isFinite(Date.parse(x));
const uuid=(x:unknown)=>typeof x==="string"&&bankUUID.test(x);
const amount=(x:unknown):x is number=>typeof x==="number"&&Number.isSafeInteger(x)&&x>=0;
const payment=new Set(["CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"]);
const refund=new Set(["NOT_REQUESTED","REQUESTED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"]);
export function requireAcademySellerBankHistory(raw:unknown,limit:number):AcademySellerBankHistory{
 const page=raw as AcademySellerBankHistory;
 if(!Number.isInteger(limit)||limit<1||limit>50||!page||page.scope!=="ACADEMY_DIRECT_BANK"||!uuid(page.identity_id)||!time(page.observed_at)||!Array.isArray(page.orders)||page.orders.length>limit)throw new Error("История продаж не подтверждена сервером.");
 const ids=new Set<string>();
 for(const row of page.orders){
  if(!row||!uuid(row.order_id)||ids.has(row.order_id)||!uuid(row.course_id)||typeof row.course_title!=="string"||!row.course_title||!time(row.ordered_at)||row.currency!=="RUB"||!amount(row.amount_minor)||row.amount_minor<=0||!amount(row.order_commission_minor)||row.order_commission_minor>row.amount_minor||typeof row.commission_policy_version!=="string"||!row.commission_policy_version||!payment.has(row.payment_state)||!refund.has(row.refund_state)||typeof row.requires_reconciliation!=="boolean"||row.fiscal_receipt_state!=="NOT_VERIFIED"||row.payout_state!=="NOT_VERIFIED")throw new Error("Заказ продавца не подтверждён сервером.");
  if((row.captured_minor===undefined)!==(row.captured_at===undefined)||(row.captured_minor!==undefined&&(row.captured_minor!==row.amount_minor||!time(row.captured_at)||row.payment_state!=="SUCCEEDED"))||(row.verified_refund_minor===undefined)!==(row.refund_confirmed_at===undefined)||(row.verified_refund_minor!==undefined&&(row.verified_refund_minor!==row.amount_minor||row.captured_minor!==row.amount_minor||!time(row.refund_confirmed_at)||row.refund_state!=="SUCCEEDED"))||((row.payment_state==="SUCCEEDED"&&row.captured_minor===undefined||row.refund_state==="SUCCEEDED"&&row.verified_refund_minor===undefined)&&!row.requires_reconciliation))throw new Error("Не согласованы подтверждённые денежные факты заказа.");
  ids.add(row.order_id);
 }
 if(page.next_cursor!==undefined&&(!uuid(page.next_cursor)||page.orders.length!==limit||page.orders.at(-1)?.order_id!==page.next_cursor))throw new Error("Страница истории не подтверждена сервером.");
 return page;
}
