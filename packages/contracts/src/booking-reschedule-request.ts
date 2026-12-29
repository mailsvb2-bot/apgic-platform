import {compareExactInstants,sameExactInstant} from "./exact-instant.ts";
import type {BookingRescheduleAppointment,BookingRescheduleRequest,BookingRescheduleRequests} from "./generated/apgic-v1";
export type RescheduleRequest=BookingRescheduleRequest;
export type RescheduleState=RescheduleRequest["state"];
export const rescheduleLabels:Record<RescheduleState,string>={PENDING:"Ожидает согласования",ACCEPTED:"Перенос подтверждён",DECLINED:"Отклонено",CANCELLED:"Отозвано",STALE:"Запись уже изменилась или время истекло"};
const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export function parseRescheduleRequest(value:unknown,bookingID:string):RescheduleRequest{
 const q=value as RescheduleRequest;
 if(!q||!uuid.test(q.id)||q.booking_id!==bookingID||typeof q.mine!=="boolean"||!Object.prototype.hasOwnProperty.call(rescheduleLabels,q.state)||![q.proposed_start,q.original_start,q.original_end,q.created_at].every(x=>typeof x==="string"&&sameExactInstant(x,x))||compareExactInstants(q.original_end,q.original_start)<=0)throw new Error("Сервер не подтвердил предложение.");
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
  ![booking.starts_at,booking.ends_at].every(x=>typeof x==="string"&&sameExactInstant(x,x))||
  compareExactInstants(booking.ends_at,booking.starts_at)<=0)throw new Error("Сервер не подтвердил текущее время записи.");
 const requests=parseRescheduleRequests(value,bookingID);
 if(requests.length>100||requests.some(q=>q.state==="PENDING"&&(booking.state!=="CONFIRMED"||
  !sameExactInstant(q.original_start,booking.starts_at)||!sameExactInstant(q.original_end,booking.ends_at))))
  throw new Error("Предложения не согласованы с текущей записью.");
 return {booking,requests};
}
// Only the canonical current appointment can move the enclosing calendar.
// Accepted history is intentionally not used to calculate the current date.
export function rescheduleAppointmentChanged(snapshot:RescheduleSnapshot,startsAt:string,endsAt:string):boolean{
 return snapshot.booking.state!=="CONFIRMED"||!sameExactInstant(snapshot.booking.starts_at,startsAt)||
  !sameExactInstant(snapshot.booking.ends_at,endsAt);
}
export function localMinuteToISO(text:string):string{
 if(!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(text))throw new Error("Укажите дату и время: ГГГГ-ММ-ДД ЧЧ:ММ.");
 const d=new Date(text);
 const pad=(n:number)=>String(n).padStart(2,"0");
 const local=(v:Date)=>`${String(v.getFullYear()).padStart(4,"0")}-${pad(v.getMonth()+1)}-${pad(v.getDate())}T${pad(v.getHours())}:${pad(v.getMinutes())}`;
 if(!Number.isFinite(d.getTime())||local(d)!==text)throw new Error("Такого местного времени нет.");
 const offsets=new Set<number>();
 for(let hour=-48;hour<=48;hour++)offsets.add(new Date(d.getTime()+hour*3600000).getTimezoneOffset());
 for(const offset of offsets){
  const alternative=new Date(d.getTime()+(offset-d.getTimezoneOffset())*60000);
  if(alternative.getTime()!==d.getTime()&&local(alternative)===text)throw new Error("Местное время неоднозначно из-за перевода часов. Выберите другое время или относительный перенос.");
 }
 return d.toISOString();
}

export type RelativeRescheduleDraft={proposed_start:string;expected_original_start:string;expected_original_end:string};
/** An absolute input is anchored when editing begins, never when submitting. */
export function rescheduleAnchorMatches(anchor:RescheduleAppointment,booking:RescheduleAppointment|null|undefined):boolean{
 return !!booking&&anchor.booking_id===booking.booking_id&&anchor.state==="CONFIRMED"&&relativeDraftMatches({proposed_start:anchor.starts_at,expected_original_start:anchor.starts_at,expected_original_end:anchor.ends_at},booking);
}
export function rescheduleDeviceZone():string{return Intl.DateTimeFormat().resolvedOptions().timeZone;}
export function absoluteRescheduleDraft(anchor:RescheduleAppointment,text:string,expectedZone?:string):RelativeRescheduleDraft{
 if(expectedZone!==undefined&&expectedZone!==rescheduleDeviceZone())throw new Error("Часовой пояс изменился. Введите новую дату заново.");
 if(!uuid.test(anchor.booking_id)||!rescheduleAnchorMatches(anchor,anchor)||compareExactInstants(anchor.ends_at,anchor.starts_at)<=0)throw new Error("Актуальное время записи не подтверждено.");
 const proposed=localMinuteToISO(text);
 if(Date.parse(proposed)<=Date.now()+15*60000)throw new Error("Новая дата должна быть позже защитного интервала 15 минут.");
 if(sameExactInstant(proposed,anchor.starts_at))throw new Error("Укажите новое время записи.");
 return {proposed_start:proposed,expected_original_start:anchor.starts_at,expected_original_end:anchor.ends_at};
}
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
 if(start%60000!==0||!sameExactInstant(booking.starts_at,new Date(start).toISOString()))throw new Error("Исходное время не кратно минуте. Выберите абсолютную дату.");
 const target=new Date(start+(direction==="earlier"?-1:1)*offset*60000);
 if(!Number.isFinite(target.getTime())||target.getUTCFullYear()<1||target.getUTCFullYear()>9999||target.getUTCSeconds()!==0||target.getUTCMilliseconds()!==0)throw new Error("Новая дата вне допустимого диапазона.");
 if(target.getTime()<=Date.now()+15*60000)throw new Error("Новая дата должна быть позже защитного интервала 15 минут.");
 return {proposed_start:target.toISOString(),expected_original_start:booking.starts_at,expected_original_end:booking.ends_at};
}
export function relativeDraftMatches(draft:RelativeRescheduleDraft,booking:RescheduleAppointment|null|undefined):boolean{
 return !!booking&&booking.state==="CONFIRMED"&&sameExactInstant(booking.starts_at,draft.expected_original_start)&&sameExactInstant(booking.ends_at,draft.expected_original_end);
}
export function requireRelativeProposalReceipt(row:RescheduleRequest,draft:RelativeRescheduleDraft):void{
 if(!row.mine||!sameExactInstant(row.proposed_start,draft.proposed_start)||!sameExactInstant(row.original_start,draft.expected_original_start)||!sameExactInstant(row.original_end,draft.expected_original_end))throw new Error("Сервер не подтвердил перенос относительно показанного времени.");
}

export function requireAnchoredProposalReceipt(row:RescheduleRequest,draft:RelativeRescheduleDraft,key:string):void{
 if(row.id!==key)throw new Error("Сервер не подтвердил идентификатор предложения.");
 requireRelativeProposalReceipt(row,draft);
}
export function recoverAnchoredProposal(snapshot:RescheduleSnapshot,draft:RelativeRescheduleDraft,key:string):RescheduleRequest{
 const row=snapshot.requests.find(q=>q.id===key);
 if(!row)throw new Error("Предложение пока не подтверждено сервером.");
 requireAnchoredProposalReceipt(row,draft,key);return row;
}

/** A decision is evidence for one immutable proposal, not for current time. */
export function requireRescheduleDecisionReceipt(value:RescheduleRequest,proposal:RescheduleRequest,decision:"ACCEPTED"|"DECLINED"|"CANCELLED"):void{
 if(value.id!==proposal.id||value.booking_id!==proposal.booking_id||value.mine!==proposal.mine||value.state!==decision||
  !sameExactInstant(value.original_start,proposal.original_start)||!sameExactInstant(value.original_end,proposal.original_end)||
  !sameExactInstant(value.proposed_start,proposal.proposed_start)||!sameExactInstant(value.created_at,proposal.created_at))
  throw new Error("RESCHEDULE_UNCONFIRMED");
}
