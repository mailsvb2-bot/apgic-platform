import type {SpecialistFinanceHistory,SpecialistFinanceHistoryItem} from "./generated/apgic-v1";
import {beneficiaryAmountLabel,describeDiscrepancy,describePayout,describeRevenueAssurance,describeSettlement,reconciliationLabels,requireFinanceOrderStatus} from "./finance-order-status.ts";
import {formatFinanceMinor} from "./finance-money.ts";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const timestamp=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
const paymentStates=["NOT_STARTED","CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"];
const refundStates=["NOT_REQUESTED","REQUESTED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"];
const invalid=()=>new Error("FINANCE_HISTORY_INVALID");
const noticeLabels={
 FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST:"Расчёт подтверждён провайдером",
 FINANCE_PAYOUT_CONFIRMED_SPECIALIST:"Выплата подтверждена провайдером",
 FINANCE_PAYOUT_REVIEW_SPECIALIST:"Противоречивые банковские сведения: требуется сверка",
} as const;

export function requireSpecialistFinanceHistory(raw:unknown,limit:number,identity?:string):SpecialistFinanceHistory {
  if(!raw||typeof raw!=="object")throw invalid();
  const data=raw as Partial<SpecialistFinanceHistory>;
  if(typeof data.identity_id!=="string"||!uuid.test(data.identity_id)||(identity!==undefined&&data.identity_id!==identity)||data.scope!=="SPECIALIST_CONSULTATIONS"||!timestamp(data.observed_at)||!Array.isArray(data.items)||data.items.length>limit)throw invalid();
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
       ||(status.settlement_status==="PROVIDER_SETTLED"?!timestamp(item.settlement_confirmed_at):item.settlement_confirmed_at!==undefined)
       ||(status.payout_status==="PROVIDER_PAID_OUT"?!timestamp(item.payout_confirmed_at):item.payout_confirmed_at!==undefined)
       ||typeof item.confirmed_refund_minor!=="string"||!/^\d{1,20}$/.test(item.confirmed_refund_minor)
       ||BigInt(item.confirmed_refund_minor)>BigInt(status.total_amount_minor)
       ||(BigInt(item.confirmed_refund_minor)>0n&&!item.payment_captured_at))throw invalid();
    if(item.notices!==undefined){
      if(!Array.isArray(item.notices)||item.notices.length>3)throw invalid();
      const roles=new Set<string>(),noticeIDs=new Set<string>();
      for(const notice of item.notices){
        if(!notice||!uuid.test(notice.notice_id)||noticeIDs.has(notice.notice_id)||roles.has(notice.purpose)
          ||!Object.hasOwn(noticeLabels,notice.purpose)||!timestamp(notice.created_at)||notice.delivery_status!=="TRANSPORT_NOT_CONFIGURED"
          ||(notice.purpose==="FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST"&&status.settlement_status!=="PROVIDER_SETTLED")
          ||(notice.purpose==="FINANCE_PAYOUT_CONFIRMED_SPECIALIST"&&status.payout_status!=="PROVIDER_PAID_OUT")
          ||(notice.purpose==="FINANCE_PAYOUT_REVIEW_SPECIALIST"&&status.payout_reason_code!=="PAYOUT_BANK_FINAL_STATUS_CONFLICT"))throw invalid();
        noticeIDs.add(notice.notice_id);roles.add(notice.purpose);
      }
    }
  }
  if(data.next_cursor!==undefined&&(!uuid.test(data.next_cursor)||data.items.length!==limit||data.next_cursor!==data.items.at(-1)?.status.order_id))throw invalid();
  return data as SpecialistFinanceHistory;
}


export const specialistFinancePageSize=20;
export function specialistFinanceHistoryPath(after=""):string{
 if(after&&!uuid.test(after))throw invalid();
 const query=new URLSearchParams({limit:String(specialistFinancePageSize)});
 if(after)query.set("after",after);
 return "/v1/finance/specialist/orders?"+query;
}
const paymentLabels:Record<string,string>={NOT_STARTED:"Оплата не начата",CREATED:"Попытка создана",SENT:"Ожидает подтверждения",PENDING:"Ожидает подтверждения",AMBIGUOUS:"Требуется сверка",FAILED_TERMINAL:"Неуспешная попытка",SUCCEEDED:"Локальный статус успешный"};
const refundLabels:Record<string,string>={NOT_REQUESTED:"Нет запроса",REQUESTED:"Запрошен",SENT:"Ожидает банка",PENDING:"Ожидает банка",AMBIGUOUS:"Требуется сверка",FAILED_TERMINAL:"Неуспешный возврат",SUCCEEDED:"Локальный статус успешный"};
export function specialistFinanceHistoryLines(item:SpecialistFinanceHistoryItem,time:(value:string)=>string):[string,string][]{
 const s=item.status,money=(raw:number|string)=>formatFinanceMinor(raw,s.currency,"symbol");
 return [
 ["Заказ зафиксирован",time(item.order_snapshot_at)],["Стоимость",money(s.total_amount_minor)],
 ["Оплата",item.payment_captured_at?"Зафиксирована в APGIC: "+time(item.payment_captured_at):paymentLabels[item.payment_state]],
 ["Комиссия по условиям заказа",money(item.order_commission_minor)+" (не факт перечисления)"],
 ["Комиссия в сформированном расчёте",s.platform_fee_minor===undefined?"Расчёт ещё не подтверждён":money(s.platform_fee_minor)],
 [beneficiaryAmountLabel(s),s.beneficiary_amount_minor===undefined?"Расчёт ещё не подтверждён":money(s.beneficiary_amount_minor)],
 ["Возврат",refundLabels[item.refund_state]+"; зафиксировано в APGIC "+money(item.confirmed_refund_minor)],
 ["Расчёт",describeSettlement(s)+(item.settlement_confirmed_at?" · "+time(item.settlement_confirmed_at):"")],
 ["Выплата",describePayout(s)+(item.payout_confirmed_at?" · "+time(item.payout_confirmed_at):"")],
 ["Сверка",reconciliationLabels[s.reconciliation_outcome]],
 ["Финансовое завершение",describeRevenueAssurance(s)],
 ...(s.discrepancy_status!=="NONE"?[["Расхождение",describeDiscrepancy(s)] as [string,string]]:[]),
 ["Фискальный чек","Не подтверждён. История расчёта не является фискальным чеком."],
 ...(item.notices??[]).map((notice):[string,string]=>[noticeLabels[notice.purpose],"Зарегистрировано в кабинете: "+time(notice.created_at)+". Внешняя доставка не подключена."]),
 ];
}
