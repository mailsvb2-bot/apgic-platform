/** Owner-scoped specialist calendar time and readback contract. Never uses the device zone. */
import {parseSpecialistWorkspace,validSpecialistBookingID,type SpecialistWorkspaceEntry,type SpecialistWorkspaceView} from "./specialist-workspace.ts";
export const SPECIALIST_SCHEDULE_IDENTITY_HEADER="X-Specialist-Schedule-Identity";
export type SchedulePolicy={timezone:string;working_days:number;start_minute:number;end_minute:number;break_start:number;break_end:number;max_meetings:number;duty_start:number;duty_end:number;priority_start:number;priority_end:number};
export type CalendarEntry=SpecialistWorkspaceEntry;
export type CalendarOffer={id:string;topic_id:string;state:string};
export const validCalendarUUID=validSpecialistBookingID;
const formatters=new Map<string,Intl.DateTimeFormat>();
function formatter(zone:string):Intl.DateTimeFormat{
 if(!zone||zone==="Local"||zone.length>128)throw Error("Часовой пояс недоступен.");
 let f=formatters.get(zone);if(!f){f=new Intl.DateTimeFormat("en-CA",{timeZone:zone,year:"numeric",month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"});formatters.set(zone,f);}return f;
}
export function validCalendarZone(zone:unknown):zone is string{
 try{if(typeof zone!=="string")return false;formatter(zone);return true;}catch{return false;}
}
const pad=(n:number)=>String(n).padStart(2,"0");
function parts(ms:number,zone:string):number[]{
 if(!Number.isFinite(ms))throw Error("Некорректное время.");
 const p=Object.fromEntries(formatter(zone).formatToParts(new Date(ms)).map(x=>[x.type,x.value]));
 const result=[p.year,p.month,p.day,p.hour,p.minute,p.second].map(Number);
 if(result.some(x=>!Number.isInteger(x))||result[3]>23)throw Error("Часовой пояс недоступен.");
 return result;
}
function wallMS(p:number[]){return Date.UTC(p[0],p[1]-1,p[2],p[3],p[4],p[5]);}
function inputParts(value:string):number[]{
 const m=/^(20[2-9]\d|2100)-(0[1-9]|1[0-2])-([0-2]\d|3[01])T([01]\d|2[0-3]):([0-5]\d)(?::([0-5]\d))?$/.exec(value);
 if(!m)throw Error("Введите дату и время: ГГГГ-ММ-ДДTЧЧ:ММ.");
 const p=m.slice(1).map(x=>Number(x??0)), d=new Date(wallMS(p));
 if(d.getUTCFullYear()!==p[0]||d.getUTCMonth()+1!==p[1]||d.getUTCDate()!==p[2])throw Error("Некорректная дата.");
 return p;
}
function inputText(p:number[]){return p[0]+"-"+pad(p[1])+"-"+pad(p[2])+"T"+pad(p[3])+":"+pad(p[4])+":"+pad(p[5]);}
function civilOffsets(wall:number,zone:string):number[]{
 const offsets=new Set<number>();
 // Sample both sides of a civil-time transition and verify every hypothesis.
 for(let h=-48;h<=48;h+=3){const t=wall+h*3600000;offsets.add(wallMS(parts(t,zone))-t);}
 return [...offsets];
}
function candidates(value:string,zone:string,knownOffsets?:number[]):number[]{
 const p=inputParts(value), wall=wallMS(p);
 return (knownOffsets??civilOffsets(wall,zone)).map(offset=>wall-offset).filter(t=>parts(t,zone).every((x,i)=>x===p[i])).sort((a,b)=>a-b);
}
export function calendarLocalISO(value:string,zone:string):string{
 const found=candidates(value,zone);
 if(!found.length)throw Error("Этого местного времени не существует в выбранном часовом поясе. Выберите другое время.");
 if(found.length!==1)throw Error("Это местное время неоднозначно при переводе часов. Выберите другое время.");
 return new Date(found[0]).toISOString();
}
export function calendarLocalDateTime(value:string|Date,zone:string):string{return inputText(parts((value instanceof Date?value.getTime():Date.parse(value)),zone));}
export function calendarDay(value:string|Date,zone:string):string{return calendarLocalDateTime(value,zone).slice(0,10);}
export function calendarMonth(zone:string,now=new Date()):string{return calendarDay(now,zone).slice(0,7);}
export function validCalendarMonth(value:string){return /^20[2-9]\d-(0[1-9]|1[0-2])$/.test(value);}
function monthBoundary(y:number,m:number,zone:string):string{
 // Midnight itself can be missing or repeated. A month range starts at the
 // earliest real instant on or after that civil boundary.
 const wall=Date.UTC(y,m-1,1),offsets=civilOffsets(wall,zone);
 for(let minute=0;minute<=48*60;minute++){
  const t=new Date(wall+minute*60000), value=t.toISOString().slice(0,19), found=candidates(value,zone,offsets);
  if(found.length)return new Date(found[0]).toISOString();
 }
 throw Error("Граница месяца недоступна.");
}
export function calendarMonthRange(month:string,zone:string):{from:string;until:string}{
 if(!validCalendarMonth(month))throw Error("Выберите корректный месяц.");
 const [y,m]=month.split("-").map(Number), next=m===12?[y+1,1]:[y,m+1];
 return {from:monthBoundary(y,m,zone),until:monthBoundary(next[0],next[1],zone)};
}
export function calendarDateLabel(value:string,zone:string):string{
 return new Intl.DateTimeFormat("ru-RU",{dateStyle:"medium",timeStyle:"short",timeZone:zone}).format(new Date(value));
}
export function calendarExactRange(value:string):{from:string;until:string}{
 const t=Date.parse(value);if(!Number.isFinite(t))throw Error("Некорректное время.");
 return {from:new Date(t-1000).toISOString(),until:new Date(t+1000).toISOString()};
}
// Reuse the canonical signed workspace parser, including exact range,
// duplicate-booking rejection and stripping all unrelated private fields.
export function parseCalendarWorkspace(value:unknown,range:{from:string;until:string},expectedIdentity:string):SpecialistWorkspaceView|null{
 try{return parseSpecialistWorkspace(value,range,expectedIdentity);}catch{return null;}
}
export function parseCalendarOffers(value:unknown):CalendarOffer[]|null{
 if(!value||typeof value!=="object")return null;
 const offers=(value as {offers?:unknown}).offers;
 if(!Array.isArray(offers)||!offers.every(x=>x&&validCalendarUUID(x.id)&&typeof x.topic_id==="string"&&typeof x.state==="string"))return null;
 return offers as CalendarOffer[];
}
/** This is current state evidence, never proof that a lost response committed. */
export function exactCurrentSlot(entries:CalendarEntry[],offer:string,start:string,end:string):CalendarEntry|null{
 if(!validCalendarUUID(offer))return null;
 const matches=entries.filter(e=>validCalendarUUID(e.slot_id)&&e.offer_id===offer&&Date.parse(e.starts_at)===Date.parse(start)&&Date.parse(e.ends_at)===Date.parse(end));
 if(!matches.length||new Set(matches.map(e=>e.slot_id)).size!==1)return null;
 return matches[0];
}
export const initialSchedulePolicy=(zone="UTC"):SchedulePolicy=>({timezone:zone,working_days:31,start_minute:540,end_minute:1080,break_start:0,break_end:0,max_meetings:6,duty_start:0,duty_end:0,priority_start:0,priority_end:0});
export function schedulePolicyValid(p:SchedulePolicy):boolean{
 const n=[p.working_days,p.start_minute,p.end_minute,p.break_start,p.break_end,p.max_meetings,p.duty_start,p.duty_end,p.priority_start,p.priority_end];
 const interval=(s:number,e:number)=>(s===0&&e===0)||(p.start_minute<=s&&s<e&&e<=p.end_minute);
 return validCalendarZone(p.timezone)&&n.every(Number.isInteger)&&p.working_days>=1&&p.working_days<=127
   &&p.start_minute>=0&&p.start_minute<p.end_minute&&p.end_minute<=1440&&p.max_meetings>=1&&p.max_meetings<=100
   &&interval(p.break_start,p.break_end)&&interval(p.duty_start,p.duty_end)&&interval(p.priority_start,p.priority_end);
}
export function parseSchedulePolicy(value:unknown,identity?:string):{identity_id:string;policy:SchedulePolicy|null}|null{
 if(!value||typeof value!=="object")return null;
 const v=value as {identity_id?:unknown;policy?:unknown};
 if(!validCalendarUUID(v.identity_id)||(identity!==undefined&&v.identity_id!==identity))return null;
 if(v.policy===null)return {identity_id:v.identity_id,policy:null};
 if(!v.policy||typeof v.policy!=="object"||!schedulePolicyValid(v.policy as SchedulePolicy))return null;
 return {identity_id:v.identity_id,policy:v.policy as SchedulePolicy};
}
export function sameSchedulePolicy(a:SchedulePolicy,b:SchedulePolicy):boolean{
 return Object.keys(initialSchedulePolicy()).every(k=>a[k as keyof SchedulePolicy]===b[k as keyof SchedulePolicy]);
}
export class ScheduleConflict extends Error {
 constructor(){super("Расписание изменилось или время больше недоступно. Обновите календарь.");}
}
export class ScheduleMutationRejected extends Error {}
export function scheduleMutationAcknowledged(response:Response):boolean{
 if(response.ok)return true;
 if(response.status===401||response.status===403)throw Error("Сессия специалиста изменилась.");
 if(response.status===409)throw new ScheduleConflict();
 if(response.status===404)throw new ScheduleMutationRejected("Сервер пока не поддерживает безопасное изменение расписания. Обновите календарь позже.");
 if(response.status>=300&&response.status<400)throw new ScheduleMutationRejected("Сервер отклонил безопасное изменение расписания: перенаправление недопустимо.");
 if(response.status>=400&&response.status<500)throw new ScheduleMutationRejected("Сервер отклонил изменение расписания.");
 return false; // an uncertain server/network outcome has readback only
}
// Only a new-slot create may preserve its draft after an explicit overlap.
 // A stale policy/incarnation, unknown 409, or any change/remove is still
 // a definitive conflict requiring current readback before another action.
export async function scheduleCreateMutationAcknowledged(response:Response):Promise<boolean>{
 if(response.status!==409)return scheduleMutationAcknowledged(response);
 let timer:ReturnType<typeof setTimeout>|undefined,body:unknown;
 try{
  body=await Promise.race([response.json(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new ScheduleConflict()),8000);})]);
 }catch{throw new ScheduleConflict();}finally{if(timer!==undefined)clearTimeout(timer);}
 if(body&&typeof body==="object"&&!Array.isArray(body)&&(body as {code?:unknown}).code==="SPECIALIST_SLOT_CONFLICT")
  throw new ScheduleMutationRejected("Время пересекается с другим слотом или уже занято. Выберите другое время.");
 throw new ScheduleConflict();
}
export function scheduleMutationDefinitive(cause:unknown):boolean{
 return cause instanceof ScheduleConflict||cause instanceof ScheduleMutationRejected||
  cause instanceof Error&&cause.message==="Сессия специалиста изменилась.";
}
export type ScheduleSlotIncarnation={offer_id:string;starts_at:string;ends_at:string;created_at:string};
export function scheduleSlotIncarnation(entry:CalendarEntry):ScheduleSlotIncarnation{
 // Keep the exact server timestamp. Rebuilding it with Date.toISOString()
 // loses the PostgreSQL microseconds and can accidentally compare a different incarnation.
 if(!entry.editable||entry.booking_id||!validCalendarUUID(entry.slot_id)||!validCalendarUUID(entry.offer_id)||
   typeof entry.slot_created_at!=="string"||!Number.isFinite(Date.parse(entry.slot_created_at))||
   !Number.isFinite(Date.parse(entry.starts_at))||!Number.isFinite(Date.parse(entry.ends_at))||Date.parse(entry.ends_at)<=Date.parse(entry.starts_at))
  throw Error("Сервер не подтвердил точную версию свободного времени. Обновите календарь.");
 return {offer_id:entry.offer_id,starts_at:entry.starts_at,ends_at:entry.ends_at,created_at:entry.slot_created_at};
}
export function schedulePolicySame(a:SchedulePolicy|null,b:SchedulePolicy|null):boolean{
 return a===null||b===null?a===b:sameSchedulePolicy(a,b);
}
function requireExpectedPolicy(p:SchedulePolicy|null){
 if(p!==null&&!schedulePolicyValid(p))throw Error("Сервер не подтвердил политику расписания.");
 return p;
}
export function conditionalSchedulePolicyRequest(expected:SchedulePolicy|null,policy:SchedulePolicy){
 if(!schedulePolicyValid(policy))throw Error("Проверьте политику расписания.");
 return {path:"/v1/specialist/schedule-policy/confirmed-owner",method:"PUT",body:{expected_policy:requireExpectedPolicy(expected),policy}};
}
export function conditionalScheduleSlotRequest(expected:SchedulePolicy|null,offer:string,from:string,until:string,entry?:CalendarEntry,remove=false){
 if(entry){
  const old=scheduleSlotIncarnation(entry);
  if(!remove&&offer!==old.offer_id)throw Error("Услуга свободного времени изменилась.");
  return {path:"/v1/specialist/slots/"+encodeURIComponent(entry.slot_id)+"/change-unused",method:"POST",
   body:{action:remove?"REMOVE":"REPLACE",expected_slot:old,expected_policy:requireExpectedPolicy(expected),...(remove?{}:{starts_at:from,ends_at:until})}};
 }
 if(remove||!validCalendarUUID(offer))throw Error("Выберите услугу.");
 return {path:"/v1/specialist/offers/"+encodeURIComponent(offer)+"/slots/confirmed-owner",method:"POST",
  body:{expected_policy:requireExpectedPolicy(expected),starts_at:from,ends_at:until}};
}
export function scheduleMinuteText(n:number){return pad(Math.floor(n/60))+":"+pad(n%60);}
export function parseScheduleMinute(s:string):number|null{
 if(s==="24:00")return 1440;
 if(!/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(s))return null;
 const [h,m]=s.split(":").map(Number);return h*60+m;
}
