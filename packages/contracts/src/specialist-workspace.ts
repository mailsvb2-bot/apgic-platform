// Shared presentation of existing specialist/live calendar truth. A booking
// mentioned by this read model is not a room grant or proof of payment.
export type SpecialistWorkspaceEntry={slot_id:string;offer_id?:string;editable?:boolean;bookable?:boolean;priority?:boolean;availability?:string;booking_id?:string;order_id?:string;booking_state?:string;consultation_state?:string;starts_at:string;ends_at:string;slot_created_at?:string;topic_id?:string};
export type SpecialistWorkspaceView={identity_id:string;from:string;until:string;entries:SpecialistWorkspaceEntry[]};
const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export const validSpecialistBookingID=(value:unknown):value is string=>typeof value==="string"&&uuid.test(value);
const bookingStates=new Set(["HELD","PENDING_PAYMENT","CONFIRMED","CANCELLED","EXPIRED","COMPLETED","NO_SHOW"]);
export function specialistMonthRange(month:string){
 if(!/^(20[2-9][0-9])-(0[1-9]|1[0-2])$/.test(month))throw Error("Выберите корректный месяц.");
 const [y,m]=month.split("-").map(Number);
 return {from:new Date(y,m-1,1).toISOString(),until:new Date(y,m,1).toISOString()};
}
export function localSpecialistMonth(value=new Date()){return `${value.getFullYear()}-${String(value.getMonth()+1).padStart(2,"0")}`;}
function parseEntry(value:unknown):SpecialistWorkspaceEntry{
 if(!value||typeof value!=="object")throw Error("WORKSPACE_ENTRY_INVALID");
 const e=value as SpecialistWorkspaceEntry;
 if(typeof e.slot_id!=="string"||!e.slot_id.trim()||e.slot_id.length>128||typeof e.starts_at!=="string"||typeof e.ends_at!=="string"
   ||!Number.isFinite(Date.parse(e.starts_at))||!Number.isFinite(Date.parse(e.ends_at))||Date.parse(e.ends_at)<=Date.parse(e.starts_at)
   ||![e.offer_id,e.booking_id,e.order_id,e.booking_state,e.consultation_state,e.topic_id,e.availability].every(x=>x===undefined||typeof x==="string")
   ||(e.slot_created_at!==undefined&&(typeof e.slot_created_at!=="string"||!Number.isFinite(Date.parse(e.slot_created_at))))
   ||![e.editable,e.bookable,e.priority].every(x=>x===undefined||typeof x==="boolean")
   ||(e.booking_id!==undefined&&(!validSpecialistBookingID(e.booking_id)||!bookingStates.has(e.booking_state??"")))
   ||(e.booking_id===undefined&&e.booking_state!==undefined)
   ||(e.order_id!==undefined&&!uuid.test(e.order_id))
   ||(e.offer_id!==undefined&&!uuid.test(e.offer_id)))throw Error("WORKSPACE_ENTRY_INVALID");
 // Do not retain unknown fields (including private participant payload).
 return {slot_id:e.slot_id,offer_id:e.offer_id,starts_at:e.starts_at,ends_at:e.ends_at,...(e.slot_created_at!==undefined?{slot_created_at:e.slot_created_at}:{}),editable:e.editable,bookable:e.bookable,priority:e.priority,availability:e.availability,booking_id:e.booking_id,order_id:e.order_id,booking_state:e.booking_state,consultation_state:e.consultation_state,topic_id:e.topic_id};
}
export function parseSpecialistWorkspace(value:unknown,range:{from:string;until:string},identity?:string):SpecialistWorkspaceView{
 if(!value||typeof value!=="object")throw Error("WORKSPACE_INVALID");
 const v=value as SpecialistWorkspaceView;
 if(!validSpecialistBookingID(v.identity_id)||(identity!==undefined&&v.identity_id!==identity)
   ||typeof v.from!=="string"||typeof v.until!=="string"||Date.parse(v.from)!==Date.parse(range.from)||Date.parse(v.until)!==Date.parse(range.until)
   ||!Array.isArray(v.entries))throw Error("WORKSPACE_INVALID");
 const entries=v.entries.map(parseEntry);
 const booked=entries.filter(e=>e.booking_id);
 if(new Set(booked.map(e=>e.booking_id)).size!==booked.length)throw Error("WORKSPACE_INVALID");
 return {identity_id:v.identity_id,from:v.from,until:v.until,entries};
}
export function specialistWorkspaceGroups(items:SpecialistWorkspaceEntry[],now=Date.now()){
 const booked=items.filter(e=>!!e.booking_id);
 const completed=booked.filter(e=>e.consultation_state==="COMPLETED");
 const upcoming=booked.filter(e=>e.booking_state==="CONFIRMED"&&e.consultation_state!=="COMPLETED"&&e.consultation_state!=="TECHNICAL_FAILURE"&&Date.parse(e.ends_at)>=now);
 const pending=booked.filter(e=>e.consultation_state!=="COMPLETED"&&(e.booking_state==="HELD"||e.booking_state==="PENDING_PAYMENT"));
 const history=booked.filter(e=>!completed.includes(e)&&!upcoming.includes(e)&&!pending.includes(e));
 return {upcoming,completed,pending,history};
}
export function specialistWorkspaceEntryState(e:SpecialistWorkspaceEntry){
 if(e.consultation_state==="COMPLETED")return "Консультация завершена";
 if(e.consultation_state==="TECHNICAL_FAILURE")return "Технический сбой подтверждён";
 if(e.booking_state==="COMPLETED")return "Запись завершена; результат уточняется";
 if(e.booking_state==="CONFIRMED")return "Запись подтверждена";
 if(e.booking_id)return ({HELD:"Зарезервировано",PENDING_PAYMENT:"Ожидает подтверждения",CANCELLED:"Запись отменена",EXPIRED:"Резерв истёк",NO_SHOW:"Неявка"} as Record<string,string>)[e.booking_state??""]??"Состояние записи не подтверждено";
 return ({BOOKABLE:"Доступно для записи",RESERVED:"Зарезервировано",BOOKED:"Занято",CLOSED:"Время закрыто",UNAVAILABLE:"Недоступно для записи"} as Record<string,string>)[e.availability??""]??"Доступность не подтверждена";
}
export const specialistConsultationMayInspect=(e:SpecialistWorkspaceEntry)=>!!e.booking_id&&(["CONFIRMED","COMPLETED"].includes(e.booking_state??"")||e.consultation_state==="TECHNICAL_FAILURE");
export const specialistConsultationMayEnter=(e:SpecialistWorkspaceEntry,now=Date.now())=>!!e.booking_id&&e.booking_state==="CONFIRMED"&&e.consultation_state!=="COMPLETED"&&e.consultation_state!=="TECHNICAL_FAILURE"&&Date.parse(e.ends_at)>now;
