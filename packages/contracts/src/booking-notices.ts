import type {BookingNotice,BookingNoticePage,BookingNoticeDelivery} from "./generated/apgic-v1.ts";

export const bookingNoticePath="/v1/client/booking-notices";
export const bookingNoticeLabels:Record<BookingNotice["purpose"],string>={
 BOOKING_CONFIRMED:"Запись подтверждена",
 BOOKING_RESCHEDULED:"Запись перенесена",
 BOOKING_RESCHEDULED_SPECIALIST:"Запись клиента перенесена",
 BOOKING_CANCELLED:"Запись отменена",
 BOOKING_CANCELLED_SPECIALIST:"Запись клиента отменена",
 BOOKING_REFUND_CONFIRMED:"Возврат подтверждён"
};
const deliveryLabels:Record<BookingNoticeDelivery["state"],string>={
 PENDING:"Ожидает отправки",SENT:"Принято сервисом отправки (доставка не подтверждена)",DELIVERED:"Доставка подтверждена",
 FAILED_RETRYABLE:"Ошибка отправки, возможна повторная попытка",SUPPRESSED:"Отправка подавлена"
};
const channelLabels:Record<BookingNoticeDelivery["channel"],string>={PUSH:"Push",EMAIL:"Эл. почта",SMS:"SMS"};
const uuid=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value);
const object=(value:unknown):value is Record<string,unknown>=>!!value&&typeof value==="object"&&!Array.isArray(value);
const owns=(map:object,key:unknown):key is string=>typeof key==="string"&&Object.hasOwn(map,key);
const exact=(value:Record<string,unknown>,keys:string[])=>Object.keys(value).length===keys.length&&keys.every(key=>Object.hasOwn(value,key));
export function parseBookingNotices(value:unknown,identity:string):BookingNoticePage{
 const invalid=()=>{throw new Error("BOOKING_NOTICE_INVALID");};
 if(!object(value)||!exact(value,["identity_id","items","truncated"])||!uuid(value.identity_id)||value.identity_id!==identity||typeof value.truncated!=="boolean"||!Array.isArray(value.items)||value.items.length>50||(value.truncated&&value.items.length!==50))return invalid();
 const ids=new Set<string>();
 for(const item of value.items){
  if(!object(item)||!exact(item,["notice_id","booking_id","purpose","recipient_role","created_at","deliveries"])||!uuid(item.notice_id)||!uuid(item.booking_id)||ids.has(item.notice_id)||!owns(bookingNoticeLabels,item.purpose)||item.recipient_role!==(item.purpose.endsWith("_SPECIALIST")?"SPECIALIST":"CLIENT")||typeof item.created_at!=="string"||!Number.isFinite(Date.parse(item.created_at))||!Array.isArray(item.deliveries)||item.deliveries.length>15)return invalid();
  ids.add(item.notice_id);
  const seen=new Set<string>();
  for(const d of item.deliveries){
   if(!object(d)||!exact(d,["channel","state","count"])||!owns(channelLabels,d.channel)||!owns(deliveryLabels,d.state)||typeof d.count!=="number"||!Number.isSafeInteger(d.count)||d.count<1||seen.has(d.channel+":"+d.state))return invalid();
   seen.add(d.channel+":"+d.state);
  }
 }
 return value as unknown as BookingNoticePage;
}
export function bookingNoticeDeliveryLines(notice:BookingNotice):string[]{
 if(notice.deliveries.length===0)return ["Уведомление зарегистрировано. Подтверждения внешней доставки нет."];
 return notice.deliveries.map(d=>channelLabels[d.channel]+": "+deliveryLabels[d.state]+" ("+d.count+")");
}
