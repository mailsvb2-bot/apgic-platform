import {requireParticipantAttendance,participantAttendanceLine} from "./live-event-participant-attendance.ts";
import type {LiveEventPurchaseHistory,LiveEventPurchaseItem,LiveEventPurchaseDetail} from "./generated/apgic-v1";
import {requireLiveEventNotices,liveEventNoticeLine} from "./live-event-notices.ts";
import {formatFinanceMinor} from "./finance-money.ts";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const isID=(v:unknown):v is string=>typeof v==="string"&&uuid.test(v);
const timestamp=(v:unknown):v is string=>typeof v==="string"&&Number.isFinite(Date.parse(v));
export const livePurchasePageLimit=20;
export const livePurchaseRefreshMS=5000;
export function livePurchasePath(after=""){
 const query=new URLSearchParams({limit:String(livePurchasePageLimit)});
 if(after){if(!isID(after))throw new Error("LIVE_PURCHASE_INVALID");query.set("after",after);}
 return "/v1/live-events/me/purchases?"+query;
}
export function requireLiveEventPurchaseHistory(raw:unknown,expectedIdentity:string,limit=livePurchasePageLimit):LiveEventPurchaseHistory {
 const invalid=()=>new Error("LIVE_PURCHASE_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const page=raw as Partial<LiveEventPurchaseHistory>;
 if(!isID(page.identity_id))throw invalid();
 if(page.identity_id!==expectedIdentity)throw new Error("LIVE_PURCHASE_SESSION_CHANGED");
 if(!timestamp(page.observed_at)||!Array.isArray(page.items)||page.items.length>limit)throw invalid();
 const ids=new Set<string>();
 for(const item of page.items){
  if(!item||!isID(item.id)||ids.has(item.id)||!isID(item.event_id)||!isID(item.product_id)
    ||typeof item.title!=="string"||!item.title||!Number.isSafeInteger(item.price_minor)||item.price_minor<=0||item.currency!=="RUB"
    ||!["ACTIVE","CONSUMED","EXPIRED","CANCELLED"].includes(item.state)||!timestamp(item.expires_at)||!timestamp(item.starts_at)
    ||!["DRAFT","PUBLISHED","LIVE","COMPLETED","CANCELLED"].includes(item.event_state)
    ||!["NOT_STARTED","CAPTURED","AWAITING_CONFIRMATION","FAILED","UNKNOWN"].includes(item.payment_status)
    ||!["NONE","REQUESTED","SENT","PENDING","AMBIGUOUS","SUCCEEDED","FAILED_TERMINAL","UNKNOWN"].includes(item.refund_status)
    ||!["NONE","REGISTERED","CANCELLED"].includes(item.registration_state)||item.payment_available!==false
    ||typeof item.payment_verified!=="boolean"
    ||(item.payment_verified&&(item.registration_state!=="REGISTERED"||item.state!=="CONSUMED"||item.payment_status!=="CAPTURED"||!["NONE","FAILED_TERMINAL"].includes(item.refund_status))))throw invalid();
  const attendance=requireParticipantAttendance(item.attendance);
  if(item.registration_state==="NONE"&&attendance!==undefined)throw invalid();
  const notices=requireLiveEventNotices(item.notices);
  if(notices.some(n=>((n.purpose==="LIVE_EVENT_REGISTERED"||n.purpose==="LIVE_EVENT_REMINDER")&&(item.event_state==="CANCELLED"||!item.payment_verified))
    ||(n.purpose==="LIVE_EVENT_CANCELLED"&&item.event_state!=="CANCELLED")
    ||(n.purpose==="LIVE_EVENT_REFUND_REQUESTED"&&!["REQUESTED","SENT","PENDING","AMBIGUOUS","FAILED_TERMINAL"].includes(item.refund_status))
    ||(n.purpose==="LIVE_EVENT_REFUND_CONFIRMED"&&item.refund_status!=="SUCCEEDED")))throw invalid();
  ids.add(item.id);
 }
 if(page.next_cursor!==undefined&&(!isID(page.next_cursor)||page.items.length!==limit||page.next_cursor!==page.items.at(-1)?.id))throw invalid();
 return page as LiveEventPurchaseHistory;
}
export function livePurchaseLines(item:LiveEventPurchaseItem):string[]{
 const payment:Record<string,string>={NOT_STARTED:"Оплата не начата",CAPTURED:"Оплата подтверждена банком",AWAITING_CONFIRMATION:"Ожидает подтверждения банка",FAILED:"Оплата не выполнена",UNKNOWN:"Статус оплаты не подтверждён"};
 const hold:Record<string,string>={ACTIVE:"Временный резерв",CONSUMED:"Резерв использован",EXPIRED:"Резерв истёк",CANCELLED:"Резерв снят"};
 const event:Record<string,string>={DRAFT:"Черновик",PUBLISHED:"Опубликовано",LIVE:"Идёт",COMPLETED:"Завершено",CANCELLED:"Отменено"};
 const refund:Record<string,string>={REQUESTED:"Возврат запрошен",SENT:"Запрос направлен, исполнение не подтверждено",PENDING:"Возврат ожидает подтверждения банка",AMBIGUOUS:"Статус возврата уточняется",SUCCEEDED:"Возврат подтверждён банком",FAILED_TERMINAL:"Возврат не исполнен",UNKNOWN:"Возврат не подтверждён"};
 return [formatFinanceMinor(item.price_minor,item.currency)+" · исходная стоимость",hold[item.state]+". "+event[item.event_state]+". "+payment[item.payment_status]+".",
  item.event_state==="CANCELLED"&&item.registration_state==="REGISTERED"?"Мероприятие отменено. Доступ закрыт. Регистрация ожидает подтверждённого возврата.":item.registration_state==="CANCELLED"&&item.refund_status==="SUCCEEDED"?"Регистрация отменена после подтверждённого возврата.":item.payment_verified?"Подтверждена оплата и регистрация. Возможность входа проверяется отдельно.":item.registration_state==="REGISTERED"?"Регистрация сохранена, право доступа не подтверждено.":"Подтверждённой регистрации нет.",
  ...(item.payment_verified&&["PUBLISHED","LIVE"].includes(item.event_state)?["Платный вход в эфир пока не настроен."]:[]),...(item.refund_status==="NONE"?[]:[refund[item.refund_status]+"."]),...(item.registration_state==="NONE"?[]:[participantAttendanceLine(item.attendance)]),...requireLiveEventNotices(item.notices).map(liveEventNoticeLine)];
}
export type LivePurchaseDetail=LiveEventPurchaseDetail;
export function livePurchaseDetailsPath(item:LiveEventPurchaseItem):string{return "/live-events/purchases/"+encodeURIComponent(item.id);}
export function livePurchaseDetailsLabel(item:LiveEventPurchaseItem):string{return item.refund_status!=="NONE"?"Проверить исходный резерв и возврат":"Открыть исходный резерв";}
export function livePurchaseDetailPath(id:string):string{if(!isID(id))throw new Error("LIVE_PURCHASE_INVALID");return "/v1/live-events/me/purchases/"+id;}
export function requireLivePurchaseDetail(raw:unknown,identity:string,id:string):LivePurchaseDetail{
 const invalid=()=>new Error("LIVE_PURCHASE_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const d=raw as LivePurchaseDetail;
 requireLiveEventPurchaseHistory({identity_id:d.identity_id,observed_at:d.observed_at,items:[d.item]},identity,1);
 if(d.item.id!==id||!timestamp(d.hold_created_at)||typeof d.current_reservation!=="boolean"
 ||(d.order_id!==undefined&&!isID(d.order_id))||(d.order_recorded_at!==undefined&&!timestamp(d.order_recorded_at))
 ||(d.order_id===undefined)!==(d.order_recorded_at===undefined)
 ||(d.captured_amount_minor!==undefined&&(d.captured_amount_minor!==d.item.price_minor||!d.order_id))
 ||(d.captured_amount_minor!==undefined)!==(d.item.payment_status==="CAPTURED")
 ||(d.refund_verified_minor!==undefined&&(d.refund_verified_minor!==d.captured_amount_minor||d.refund_verified_minor<=0))
 ||(d.refund_verified_minor!==undefined)!==(d.item.refund_status==="SUCCEEDED")
 ||(d.registration_id!==undefined&&!isID(d.registration_id))
 ||(d.registration_id!==undefined)!==(d.item.registration_state!=="NONE")
 ||d.fiscal_receipt_state!==(d.captured_amount_minor!==undefined?"NOT_VERIFIED":"NOT_APPLICABLE")
 ||d.media_entry_state!=="PAID_SERVICE_NOT_CONFIGURED")throw invalid();
 return d;
}
export function livePurchaseDetailLines(d:LivePurchaseDetail):string[]{
 return [
 d.current_reservation?"Это текущий резерв мероприятия.":"Это предыдущий резерв; более новый резерв не заменяет эту запись.",
 "Исходный резерв: "+d.item.id,
 "Создан: "+new Date(d.hold_created_at).toLocaleString("ru-RU"),
 ...(d.order_id?["Исходный заказ: "+d.order_id,"Зафиксирован: "+new Date(d.order_recorded_at!).toLocaleString("ru-RU")]:["Заказ не создан."]),
 ...(d.captured_amount_minor!==undefined?["Подтверждённая оплата: "+formatFinanceMinor(d.captured_amount_minor,d.item.currency),"Фискальный чек не подтверждён."]:[]),
 ...(d.refund_verified_minor!==undefined?["Подтверждённый возврат: "+formatFinanceMinor(d.refund_verified_minor,d.item.currency)]:[]),
 ...(d.item.payment_status==="AWAITING_CONFIRMATION"?["Ожидайте подтверждения исходного заказа; не создавайте новый платёж."]:[]),
 ...livePurchaseLines(d.item).filter(line=>line!=="Платный вход в эфир пока не настроен."),"Платный вход в эфир пока не настроен."
 ];
}
