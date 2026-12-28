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

export type BookingNoticeRole="CLIENT"|"SPECIALIST";
export type BookingNoticeHistoryItem={notice_id:string;subject_kind:"BOOKING"|"WAITLIST";subject_id:string;purpose:BookingNotice["purpose"]|"WAITLIST_AVAILABLE";recipient_role:BookingNoticeRole;created_at:string;deliveries:BookingNoticeDelivery[]};
export type BookingNoticeHistoryPage={identity_id:string;role:BookingNoticeRole;items:BookingNoticeHistoryItem[];next_cursor?:string};
export const bookingNoticeHistoryEndpoint="/v1/client/booking-notices/history";
export function bookingNoticeHistoryPath(role:BookingNoticeRole,after=""):string{
 if(!["CLIENT","SPECIALIST"].includes(role)||(after!==""&&!uuid(after)))throw Error("BOOKING_NOTICE_INVALID");
 return bookingNoticeHistoryEndpoint+"?role="+role+(after?"&after="+encodeURIComponent(after):"");
}
// Both native and Web read only the dedicated signed history route. A
// redirect is not an alternate endpoint or permission to expose the owner.
export function bookingNoticeHistoryRequest(role:BookingNoticeRole,identity:string,after=""):{path:string;init:RequestInit}{
 if(!uuid(identity))throw Error("BOOKING_NOTICE_INVALID");
 return {path:bookingNoticeHistoryPath(role,after),init:{redirect:"error",headers:{"X-Booking-Notice-Identity":identity}}};
}
export function parseBookingNoticeHistory(value:unknown,identity:string,role:BookingNoticeRole,after=""):BookingNoticeHistoryPage{
 const invalid=()=>{throw Error("BOOKING_NOTICE_INVALID");};
 if(!object(value)||!exact(value,value.next_cursor===undefined?["identity_id","role","items"]:["identity_id","role","items","next_cursor"])||
 !uuid(value.identity_id)||value.identity_id!==identity||value.role!==role||!["CLIENT","SPECIALIST"].includes(role)||
 !Array.isArray(value.items)||value.items.length>50||(after!==""&&!uuid(after)))return invalid();
 if(value.next_cursor!==undefined&&(!uuid(value.next_cursor)||value.items.length!==50||value.next_cursor!==value.items.at(-1)?.notice_id||value.next_cursor===after))return invalid();
 const ids=new Set<string>();
 for(const item of value.items){
  if(!object(item)||!exact(item,["notice_id","subject_id","subject_kind","purpose","recipient_role","created_at","deliveries"])||
  !uuid(item.notice_id)||!uuid(item.subject_id)||ids.has(item.notice_id)||item.notice_id===after||item.recipient_role!==role||
  typeof item.created_at!=="string"||!Number.isFinite(Date.parse(item.created_at))||!Array.isArray(item.deliveries)||item.deliveries.length>15)return invalid();
  if(item.subject_kind==="WAITLIST"){
   if(role!=="CLIENT"||item.purpose!=="WAITLIST_AVAILABLE")return invalid();
  }else if(item.subject_kind!=="BOOKING"||!owns(bookingNoticeLabels,item.purpose)||role!==(item.purpose.endsWith("_SPECIALIST")?"SPECIALIST":"CLIENT"))return invalid();
  ids.add(item.notice_id);
  const seen=new Set<string>();
  for(const d of item.deliveries){
   if(!object(d)||!exact(d,["channel","state","count"])||!owns(channelLabels,d.channel)||!owns(deliveryLabels,d.state)||typeof d.count!=="number"||!Number.isSafeInteger(d.count)||d.count<1||seen.has(d.channel+":"+d.state))return invalid();
   seen.add(d.channel+":"+d.state);
  }
 }
 return value as unknown as BookingNoticeHistoryPage;
}
export function bookingNoticeHistoryTitle(item:BookingNoticeHistoryItem):string{
 return item.purpose==="WAITLIST_AVAILABLE"?"Ранее найдено подходящее время":bookingNoticeLabels[item.purpose];
}
export function bookingNoticeHistorySubject(item:BookingNoticeHistoryItem):string{
 return item.subject_kind==="WAITLIST"?"История листа ожидания. Наличие времени сейчас не подтверждено.":"Запись "+item.subject_id;
}
export function bookingNoticeHistoryDeliveryLines(item:BookingNoticeHistoryItem):string[]{
 if(item.deliveries.length===0)return ["Уведомление зарегистрировано. Подтверждения внешней доставки нет."];
 return item.deliveries.map(d=>(item.subject_kind==="WAITLIST"?"История доставки: ":"")+channelLabels[d.channel]+": "+deliveryLabels[d.state]+" ("+d.count+")");
}
