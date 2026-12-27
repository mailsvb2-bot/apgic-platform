import type {FinanceLiveEventRefundReadback as Readback} from "./generated/apgic-v1";
const uuid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
export const isID=(v:unknown):v is string=>typeof v==="string"&&uuid.test(v);
const date=(v:unknown):v is string=>typeof v==="string"&&Number.isFinite(Date.parse(v));
export const states:Record<string,string>={REQUESTED:"Запрошен, не отправлен",SENT:"Отправлен, результат не подтверждён",PENDING:"Ожидает подтверждения",AMBIGUOUS:"Результат неясен",SUCCEEDED:"Завершён (проверяйте доказательства отдельно)",FAILED_TERMINAL:"Не исполнен"};
export const proofs:Record<string,string>={SIGNED_REFUND_RECORDED:"Подписанный возврат и точная обратная проводка подтверждены",SIGNED_RECOVERY_QUEUED:"Подписанное уведомление ожидает обработки; возврат ещё не доказан",REVIEW_REQUIRED:"Доказательства неполны или противоречивы; требуется сверка",NOT_PROVEN:"Подписанное доказательство возврата отсутствует"};
export const observations:Record<string,string>={BANK_REFUNDED_AT_OBSERVATION:"Банк сообщил REFUNDED при предыдущем опросе; это не подтверждает проводку",CHECK_SCHEDULED:"Сверка запланирована; подтверждённого результата нет",NOT_RECORDED:"Подтверждённое наблюдение банка отсутствует"};
export function isLiveEventRefundReadback(value:unknown,target:string,identity:string):value is Readback{
 if(!value||typeof value!=="object")return false;
 const r=value as Partial<Readback>;
 if(r.refund_id!==target||r.operator_identity_id!==identity||![r.refund_id,r.operator_identity_id,r.order_id,r.attempt_id,r.event_id,r.hold_id].every(isID)||!date(r.observed_at)||!Number.isSafeInteger(r.amount_minor)||Number(r.amount_minor)<=0||r.currency!=="RUB"||!r.refund_state||!Object.hasOwn(states,r.refund_state)||!r.refund_proof||!Object.hasOwn(proofs,r.refund_proof)||!r.observation_status||!Object.hasOwn(observations,r.observation_status)||!["live-event-late-capture-v1","live-event-organizer-cancellation-v1"].includes(r.policy??""))return false;
 if(r.captured_minor!==undefined&&r.captured_minor!==r.amount_minor)return false;
 const verified=r.refund_proof==="SIGNED_REFUND_RECORDED";
 if(verified?(r.refund_state!=="SUCCEEDED"||r.verified_refund_minor!==r.amount_minor||r.captured_minor!==r.amount_minor||!date(r.verified_refund_at)):r.verified_refund_minor!==undefined||r.verified_refund_at!==undefined)return false;
 if(r.refund_state==="SUCCEEDED"&&!verified&&r.refund_proof!=="REVIEW_REQUIRED")return false;
 if(r.refund_proof==="SIGNED_RECOVERY_QUEUED"&&!date(r.recovery_received_at))return false;
 if(r.recovery_received_at!==undefined&&!date(r.recovery_received_at))return false;
 if(r.observation_status==="BANK_REFUNDED_AT_OBSERVATION"?!date(r.bank_observed_refunded_at):r.bank_observed_refunded_at!==undefined)return false;
 if(r.observation_status==="CHECK_SCHEDULED"?!date(r.retry_after):r.retry_after!==undefined)return false;
 return true;
}
