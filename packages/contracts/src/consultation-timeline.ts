import type {ConsultationTimeline} from "./generated/apgic-v1";
import {validConsultationBookingID} from "./consultation-access.ts";

const facts:Record<string,string>={
 READY:"Готовность участника подтверждена",JOINED:"Подключение подтверждено провайдером",
 STARTED:"Медиасеанс начат",LEFT:"Отключение участника",RECOVERY_STARTED:"Восстановление связи",
 RECOVERY_SUCCEEDED:"Связь восстановлена",TECHNICAL_FAILURE:"Технический сбой подтверждён",ENDED:"Сеанс завершён провайдером",
};
const actions:Record<string,string>={
 RETRY_SAME_PROVIDER:"Повторное подключение",FALLBACK_PROVIDER:"Резервный медиапровайдер",
 RESCHEDULE:"Перенос",REFUND:"Возврат",
};
const bookingStates:Record<string,string>={HELD:"Время зарезервировано",PENDING_PAYMENT:"Ожидает оплаты",CONFIRMED:"Подтверждена",CANCELLED:"Отменена",EXPIRED:"Срок резерва истёк",COMPLETED:"Завершена",NO_SHOW:"Не состоялась"};
const consultationStates:Record<string,string>={SCHEDULED:"Запланирован",READY:"Готов к началу",IN_PROGRESS:"Идёт",RECOVERING:"Восстанавливается",TECHNICAL_FAILURE:"Технический сбой",COMPLETED:"Завершён"};
// Only the canonical action-specific reason vocabulary may reach users. Historical or
// provider-specific opaque strings are not display text; action remains authoritative.
const reasonLabels:Record<string, Record<string,string>>={
 RETRY_SAME_PROVIDER:{COMM_RECOVERY_RETRY:"Повторная попытка связи"},
 FALLBACK_PROVIDER:{COMM_RECOVERY_FALLBACK:"Переключение для восстановления связи"},
 RESCHEDULE:{COMM_RECOVERY_EXHAUSTED_RESCHEDULE:"Попытки восстановления исчерпаны"},
 REFUND:{COMM_RECOVERY_EXHAUSTED_REFUND:"Попытки восстановления исчерпаны"},
};
const roles=new Set(["CLIENT","SPECIALIST","SYSTEM"]);
function own(record:Record<string,string>,key:unknown):key is string {
 return typeof key==="string"&&Object.hasOwn(record,key);
}
function text(value:unknown):value is string {
 return typeof value==="string"&&value.trim().length>0;
}
function date(value:unknown):value is string {
 return typeof value==="string"&&Number.isFinite(Date.parse(value));
}
function ordered<T>(items:T[],time:(item:T)=>string):boolean {
 return items.every((x,i)=>i===0||Date.parse(time(items[i-1]))<=Date.parse(time(x)));
}
export function requireConsultationTimeline(input:unknown,bookingID:string):ConsultationTimeline {
 const v=input as Partial<ConsultationTimeline>|null;
 if(!validConsultationBookingID(bookingID)||!v||typeof v!=="object"||v.booking_id!==bookingID||
  !own(bookingStates,v.booking_state)||!own(consultationStates,v.consultation_state)||
  v.requires_followup!==(v.consultation_state==="TECHNICAL_FAILURE")||
  !Array.isArray(v.facts)||!Array.isArray(v.recovery)||
  !v.facts.every(x=>x&&own(facts,x.fact_type)&&roles.has(x.role)&&text(x.evidence_ref)&&date(x.occurred_at))||
  !v.recovery.every(x=>x&&own(actions,x.action)&&text(x.reason_code)&&date(x.decided_at)&&
    (x.followup_path_ref===undefined||typeof x.followup_path_ref==="string"))||
  !ordered(v.facts,x=>x.occurred_at)||!ordered(v.recovery,x=>x.decided_at))
  throw Error("CONSULT_TIMELINE_INVALID");
 return v as ConsultationTimeline;
}
export function consultationTimelineFactLabel(fact:ConsultationTimeline["facts"][number]):string {
 return facts[fact.fact_type]+(fact.role==="SYSTEM"?"":fact.role==="CLIENT"?" (клиент)":" (специалист)");
}
export function consultationTimelineRecoveryLabel(fact:ConsultationTimeline["recovery"][number]):string {
 const labels=reasonLabels[fact.action];
 return actions[fact.action]+(own(labels,fact.reason_code)?" — "+labels[fact.reason_code]:"");
}
export function consultationTimelineStateLabel(timeline:ConsultationTimeline):{consultation:string;booking:string} {
 return {consultation:consultationStates[timeline.consultation_state],booking:bookingStates[timeline.booking_state]};
}
export function consultationTimelineMessage(timeline:ConsultationTimeline):string {
 return timeline.requires_followup
  ?"Зафиксирован технический сбой. Решение о переносе или возврате проверяется отдельно; повторная оплата автоматически не требуется."
  :"";
}
