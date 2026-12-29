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

export type RelativeRescheduleDraft={proposed_start:string;expected_original_start:string;expected_original_end:string};
// Days here are elapsed 24-hour periods, not calendar arithmetic. The exact
// local date and time is displayed before a participant confirms the proposal.
export function relativeRescheduleDraft(booking:RescheduleAppointment,direction:"earlier"|"later",days:string,hours:string,minutes:string):RelativeRescheduleDraft{
 if(direction!=="earlier"&&direction!=="later")throw new Error("Укажите направление переноса.");
 const parts=[days,hours,minutes].map(value=>{
  if(!/^\d+$/.test(value))throw new Error("Укажите целое неотрицательное количество дней, часов и минут.");
  const n=Number(value);if(!Number.isSafeInteger(n))throw new Error("Слишком большой интервал.");return n;
 });
 const offset=parts[0]*1440+parts[1]*60+parts[2];
 const start=Date.parse(booking.starts_at),end=Date.parse(booking.ends_at);
 if(booking.state!=="CONFIRMED"||!Number.isFinite(start)||!Number.isFinite(end)||end<=start||!Number.isSafeInteger(offset)||offset<=0||!Number.isSafeInteger(offset*60000))throw new Error("Укажите ненулевой интервал для подтверждённой записи.");
 const target=new Date(start+(direction==="earlier"?-1:1)*offset*60000);
 if(!Number.isFinite(target.getTime())||target.getUTCFullYear()<1||target.getUTCFullYear()>9999||target.getUTCSeconds()!==0||target.getUTCMilliseconds()!==0)throw new Error("Новая дата вне допустимого диапазона.");
 if(target.getTime()<=Date.now()+15*60000)throw new Error("Новая дата должна быть позже защитного интервала 15 минут.");
 return {proposed_start:target.toISOString(),expected_original_start:booking.starts_at,expected_original_end:booking.ends_at};
}
export function relativeDraftMatches(draft:RelativeRescheduleDraft,booking:RescheduleAppointment|null|undefined):boolean{
 return !!booking&&booking.state==="CONFIRMED"&&Date.parse(booking.starts_at)===Date.parse(draft.expected_original_start)&&Date.parse(booking.ends_at)===Date.parse(draft.expected_original_end);
}
export function requireRelativeProposalReceipt(row:RescheduleRequest,draft:RelativeRescheduleDraft):void{
 if(!row.mine||Date.parse(row.proposed_start)!==Date.parse(draft.proposed_start)||Date.parse(row.original_start)!==Date.parse(draft.expected_original_start)||Date.parse(row.original_end)!==Date.parse(draft.expected_original_end))throw new Error("Сервер не подтвердил перенос относительно показанного времени.");
}
