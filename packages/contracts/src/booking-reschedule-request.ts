import type {BookingRescheduleAppointment,BookingRescheduleRequest,BookingRescheduleRequests} from "./generated/apgic-v1";
export type RescheduleRequest=BookingRescheduleRequest;
export type RescheduleState=RescheduleRequest["state"];
export const rescheduleLabels:Record<RescheduleState,string>={PENDING:"Ожидает согласования",ACCEPTED:"Перенос подтверждён",DECLINED:"Отклонено",CANCELLED:"Отозвано",STALE:"Запись уже изменилась или время истекло"};
const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export function parseRescheduleRequest(value:unknown,bookingID:string):RescheduleRequest{
 const q=value as RescheduleRequest;
 if(!q||!uuid.test(q.id)||q.booking_id!==bookingID||typeof q.mine!=="boolean"||!Object.prototype.hasOwnProperty.call(rescheduleLabels,q.state)||![q.proposed_start,q.original_start,q.original_end,q.created_at].every(x=>typeof x==="string"&&Number.isFinite(Date.parse(x)))||Date.parse(q.original_end)<=Date.parse(q.original_start))throw new Error("Сервер не подтвердил предложение.");
 return q;
}
export function parseRescheduleRequests(value:unknown,bookingID:string):RescheduleRequest[]{
 const rows=(value as {requests?:unknown})?.requests;
 if(!Array.isArray(rows))throw new Error("Список предложений недоступен.");
 const result=rows.map(q=>parseRescheduleRequest(q,bookingID));
 if(new Set(result.map(q=>q.id)).size!==result.length)throw new Error("Некорректный список предложений.");
 return result;
}
const bookingStates=new Set(["HELD","PENDING_PAYMENT","CONFIRMED","CANCELLED","EXPIRED","COMPLETED","NO_SHOW"]);
export type RescheduleSnapshot=BookingRescheduleRequests;
export type RescheduleAppointment=BookingRescheduleAppointment;
export function parseRescheduleSnapshot(value:unknown,bookingID:string):RescheduleSnapshot{
 const booking=(value as {booking?:RescheduleAppointment})?.booking;
 if(!booking||booking.booking_id!==bookingID||!uuid.test(booking.booking_id)||!bookingStates.has(booking.state)||
  ![booking.starts_at,booking.ends_at].every(x=>typeof x==="string"&&Number.isFinite(Date.parse(x)))||
  Date.parse(booking.ends_at)<=Date.parse(booking.starts_at))throw new Error("Сервер не подтвердил текущее время записи.");
 const requests=parseRescheduleRequests(value,bookingID);
 if(requests.length>100||requests.some(q=>q.state==="PENDING"&&(booking.state!=="CONFIRMED"||
  Date.parse(q.original_start)!==Date.parse(booking.starts_at)||Date.parse(q.original_end)!==Date.parse(booking.ends_at))))
  throw new Error("Предложения не согласованы с текущей записью.");
 return {booking,requests};
}
// Only the canonical current appointment can move the enclosing calendar.
// Accepted history is intentionally not used to calculate the current date.
export function rescheduleAppointmentChanged(snapshot:RescheduleSnapshot,startsAt:string,endsAt:string):boolean{
 return snapshot.booking.state!=="CONFIRMED"||Date.parse(snapshot.booking.starts_at)!==Date.parse(startsAt)||
  Date.parse(snapshot.booking.ends_at)!==Date.parse(endsAt);
}
export function localMinuteToISO(text:string):string{
 if(!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(text))throw new Error("Укажите дату и время: ГГГГ-ММ-ДД ЧЧ:ММ.");
 const d=new Date(text);
 const pad=(n:number)=>String(n).padStart(2,"0");
 const roundtrip=`${d.getFullYear()}-${pad(d.getMonth()+1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
 if(!Number.isFinite(d.getTime())||roundtrip!==text)throw new Error("Такого местного времени нет.");
 return d.toISOString();
}
