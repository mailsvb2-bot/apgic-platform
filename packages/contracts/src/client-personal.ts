import type {BookingRescheduleAppointment} from "./generated/apgic-v1";
import {validConsultationBookingID} from "./consultation-access.ts";
// Shared presentation contract. APGIC PostgreSQL owns the canonical facts.
export type ClientPersonalPreferences = {
  display_name: string;
  locale: "ru" | "en";
  time_zone: string;
  updated_at?: string;
};
// A personal cabinet uses the confirmed profile zone, not the browser/device
// zone. Include the UTC offset so a repeated DST wall-clock hour is unambiguous.
// On an older runtime or invalid legacy zone, explicitly show UTC; never imply
// the device-local clock represents a confirmed profile zone.
export function personalDateTime(iso:string,zone:string):string {
 const date=new Date(iso);
 if(!Number.isFinite(date.getTime()))return "Дата и время не подтверждены";
 try {
  if(!zone.trim())throw Error("missing zone");
  const format=new Intl.DateTimeFormat("ru-RU",{dateStyle:"medium",timeStyle:"short",timeZone:zone});
  const offset=new Intl.DateTimeFormat("en-GB",{timeZone:zone,timeZoneName:"longOffset"}).formatToParts(date).find(part=>part.type==="timeZoneName")?.value;
  if(!offset)throw Error("missing offset");
  return `${format.format(date)} (${zone}, ${offset})`;
 }catch{return `${date.toISOString().slice(0,16).replace("T"," ")} (UTC)`;}
}
const purchaseAttemptStates = ["NOT_STARTED","CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"] as const;
const purchaseRefundStates = ["NOT_REQUESTED","REQUESTED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"] as const;
export type ConsultationPurchase = {
  amount_minor:number; currency:string;
  attempt_state:typeof purchaseAttemptStates[number];
  payment_verified:boolean;
  refund_state:typeof purchaseRefundStates[number];
  refund_verified_minor?:number;
  refund_notification_state?:"INTENT_CREATED_TRANSPORT_BLOCKED"|"NOT_RECORDED";
  requires_reconciliation:boolean;
};
function validPurchase(p: ConsultationPurchase): boolean {
  return !!p && typeof p==="object" && Number.isSafeInteger(p.amount_minor)&&p.amount_minor>0&&
    typeof p.currency==="string"&&/^[A-Z]{3}$/.test(p.currency)&&
    purchaseAttemptStates.includes(p.attempt_state)&&purchaseRefundStates.includes(p.refund_state)&&
    typeof p.payment_verified==="boolean"&&typeof p.requires_reconciliation==="boolean"&&
    (!p.payment_verified||p.attempt_state==="SUCCEEDED")&&
    (p.refund_verified_minor===undefined||(p.payment_verified&&p.refund_state==="SUCCEEDED"&&
      Number.isSafeInteger(p.refund_verified_minor)&&p.refund_verified_minor>0&&p.refund_verified_minor<=p.amount_minor))&&
    (p.refund_notification_state===undefined||(p.refund_verified_minor!==undefined&&["INTENT_CREATED_TRANSPORT_BLOCKED","NOT_RECORDED"].includes(p.refund_notification_state)))&&
    (!((p.attempt_state==="SUCCEEDED"&&!p.payment_verified)||p.attempt_state==="AMBIGUOUS"||
      p.refund_state==="AMBIGUOUS"||(p.refund_state==="SUCCEEDED"&&p.refund_verified_minor===undefined))||p.requires_reconciliation);
}
// Shared Web/native display. Financial state never grants consultation access.
export function consultationPurchaseSummary(p:ConsultationPurchase):string[] {
  const money=(minor:number)=>new Intl.NumberFormat("ru-RU",{style:"currency",currency:p.currency,minimumFractionDigits:2,maximumFractionDigits:2}).format(minor/100);
  const payment=p.payment_verified?"Оплата подтверждена":p.attempt_state==="FAILED_TERMINAL"?"Оплата не прошла":
    p.attempt_state==="NOT_STARTED"?"Оплата не начата":p.attempt_state==="CREATED"?"Платёж подготовлен":
    p.requires_reconciliation?"Оплата требует сверки":"Ожидается подтверждение оплаты";
  const refund=p.refund_verified_minor!==undefined?"Возврат подтверждён: "+money(p.refund_verified_minor):
    p.refund_state==="NOT_REQUESTED"?"":p.refund_state==="FAILED_TERMINAL"?"Возврат не исполнен":
    p.refund_state==="AMBIGUOUS"||p.refund_state==="SUCCEEDED"?"Возврат требует сверки":
    "Возврат запрошен, исполнение не подтверждено";
  return ["Стоимость заказа: "+money(p.amount_minor),payment,...(refund?[refund]:[]),
    ...(p.refund_notification_state==="INTENT_CREATED_TRANSPORT_BLOCKED"?["Уведомление о возврате зарегистрировано, внешняя доставка не подключена."]:p.refund_notification_state==="NOT_RECORDED"?["Отдельное уведомление о возврате не зарегистрировано."]:[]),
    ...(p.payment_verified?["Фискальный чек в APGIC не подтверждён."]:[])];
}
export type ClientPersonalBooking = {
  booking_id: string;
  state: "HELD" | "PENDING_PAYMENT" | "CONFIRMED" | "CANCELLED" | "EXPIRED" | "COMPLETED" | "NO_SHOW";
  starts_at: string;
  ends_at: string;
  specialist_name: string;
  specialist_profession: string;
  consultation_state?: "SCHEDULED" | "READY" | "IN_PROGRESS" | "RECOVERING" | "TECHNICAL_FAILURE" | "COMPLETED";
  order_id?: string;
  consultation_purchase?: ConsultationPurchase;
  client_progress?: "IMPROVED" | "UNCHANGED" | "WORSE" | "UNSURE";
  match_satisfaction?: number;
};
export type ClientPersonalRequest = {
  id: string;
  state: "DRAFT" | "CONFIRMED";
  topics: string[];
  created_at: string;
};
export type ClientPersonalView = {
  identity_id: string;
  as_of: string;
  preferences: ClientPersonalPreferences;
  upcoming: ClientPersonalBooking[];
  history: ClientPersonalBooking[];
  requests: ClientPersonalRequest[];
  next_history_cursor?: string;
  next_upcoming_cursor?: string;
  next_request_cursor?: string;
};

const progressStates = new Set(["IMPROVED","UNCHANGED","WORSE","UNSURE"]);
const states = new Set(["HELD","PENDING_PAYMENT","CONFIRMED","CANCELLED","EXPIRED","COMPLETED","NO_SHOW"]);
const consultStates = new Set(["SCHEDULED","READY","IN_PROGRESS","RECOVERING","TECHNICAL_FAILURE","COMPLETED"]);
function record(value: unknown): Record<string, unknown> {
  if (value === null || typeof value !== "object" || Array.isArray(value)) throw new Error("PERSONAL_RESPONSE_INVALID");
  return value as Record<string, unknown>;
}
function validBooking(value: unknown): value is ClientPersonalBooking {
  if (value === null || typeof value !== "object") return false;
  const b = value as Partial<ClientPersonalBooking>;
  return typeof b.booking_id === "string" && b.booking_id.length === 36 &&
    typeof b.state === "string" && states.has(b.state) &&
    typeof b.specialist_name === "string" && typeof b.specialist_profession === "string" &&
    typeof b.starts_at === "string" && Number.isFinite(Date.parse(b.starts_at)) &&
    typeof b.ends_at === "string" && Number.isFinite(Date.parse(b.ends_at)) &&
    (b.consultation_state === undefined || consultStates.has(b.consultation_state)) &&
    (b.order_id === undefined || (typeof b.order_id === "string" && b.order_id.length === 36)) &&
    (b.consultation_purchase === undefined || (b.order_id!==undefined && validPurchase(b.consultation_purchase))) &&
    (b.client_progress === undefined || progressStates.has(b.client_progress)) &&
    (b.match_satisfaction === undefined || (Number.isInteger(b.match_satisfaction) && b.match_satisfaction >= 1 && b.match_satisfaction <= 5));
}
export function parseClientPersonalView(value: unknown): ClientPersonalView {
  const v = record(value);
  const p = record(v.preferences);
  if (typeof v.identity_id !== "string" || v.identity_id.length !== 36 ||
      typeof v.as_of !== "string" || !Number.isFinite(Date.parse(v.as_of)) ||
      typeof p.display_name !== "string" || (p.locale !== "ru" && p.locale !== "en") ||
      typeof p.time_zone !== "string" || !Array.isArray(v.upcoming) || !Array.isArray(v.history) ||
      !v.upcoming.every(validBooking) || !v.history.every(validBooking) ||
      !Array.isArray(v.requests) || !requestPageItemsValid(v.requests,v.next_request_cursor) ||
      (v.next_history_cursor !== undefined && typeof v.next_history_cursor !== "string") ||
      (v.next_upcoming_cursor !== undefined && (typeof v.next_upcoming_cursor !== "string" || v.next_upcoming_cursor.length<1 || v.next_upcoming_cursor.length>200))) {
    throw new Error("PERSONAL_RESPONSE_INVALID");
  }
  return {...v,requests:(v.requests as ClientPersonalRequest[]).map(requestMetadata)} as ClientPersonalView;
}
// A confirmed preference receipt owns only these profile fields. Preserve
// loaded pages and independent booking/history operations on the same owner.
export function reconcilePersonalPreferences(view:ClientPersonalView,identity:string,receipt:ClientPersonalPreferences):ClientPersonalView {
 if(view.identity_id!==identity)return view;
 return {...view,preferences:receipt};
}
// A signed reschedule snapshot already owns the exact current appointment.
// Patch only the matching confirmed booking's interval. Do not reload/unmount
// the entire personal workspace and destroy an unrelated payment readback,
// draft, or active waitlist command. State changes use a full owner reload.
export function reconcilePersonalAppointment(view:ClientPersonalView,appointment:BookingRescheduleAppointment):ClientPersonalView {
 if(appointment.state!=="CONFIRMED"||!validConsultationBookingID(appointment.booking_id)||
  !Number.isFinite(Date.parse(appointment.starts_at))||!Number.isFinite(Date.parse(appointment.ends_at))||
  Date.parse(appointment.ends_at)<=Date.parse(appointment.starts_at))return view;
 const found=view.upcoming.find(x=>x.booking_id===appointment.booking_id&&x.state==="CONFIRMED");
 if(!found)return view;
 if(Date.parse(found.starts_at)===Date.parse(appointment.starts_at)&&micros(found.starts_at)===micros(appointment.starts_at)&&Date.parse(found.ends_at)===Date.parse(appointment.ends_at)&&micros(found.ends_at)===micros(appointment.ends_at))return view;
 return {...view,upcoming:view.upcoming.map(x=>x===found?{...x,starts_at:appointment.starts_at,ends_at:appointment.ends_at}:x)
  .sort(compareUpcoming)};
}
// A scoped 404 is ambiguous. Only a fresh signed personal projection can
// distinguish unchanged ownership from an account switch or removed booking.
export function personalBookingScope(fresh:ClientPersonalView,identity:string,bookingID:string):"OWNED"|"BOOKING_REMOVED"|"SESSION_CHANGED"|"NEEDS_EXACT" {
 if(fresh.identity_id!==identity)return "SESSION_CHANGED";
 return fresh.upcoming.some(x=>x.booking_id===bookingID)?"OWNED":fresh.next_upcoming_cursor||fresh.upcoming.length>=30?"NEEDS_EXACT":"BOOKING_REMOVED";
}
export const personalBookingLabel: Record<ClientPersonalBooking["state"], string> = {
  HELD: "Время удерживается", PENDING_PAYMENT: "Ожидает оплаты",
  CONFIRMED: "Подтверждена", CANCELLED: "Отменена",
  EXPIRED: "Время истекло", COMPLETED: "Завершена",
  NO_SHOW: "Не состоялась",
};
export const personalConsultationLabel: Record<NonNullable<ClientPersonalBooking["consultation_state"]>, string> = {
  SCHEDULED:"Запланирована",READY:"Участники готовы",IN_PROGRESS:"Идёт",
  RECOVERING:"Восстанавливается",TECHNICAL_FAILURE:"Технический сбой",COMPLETED:"Завершена",
};

export type ClientPersonalCheckInInput = {
  booking_id: string;
  progress_code: "IMPROVED" | "UNCHANGED" | "WORSE" | "UNSURE";
  match_satisfaction?: number;
};
export type ConfirmedPersonalCheckIn = ClientPersonalCheckInInput & {recorded_at:string};

// The signed immutable receipt owns these two feedback fields only. Preserve
// the current history anchor, loaded rows, unrelated preferences and requests.
export function reconcilePersonalCheckIn(view:ClientPersonalView,identity:string,receipt:ConfirmedPersonalCheckIn):ClientPersonalView {
 if(view.identity_id!==identity||!validConsultationBookingID(receipt.booking_id)||!progressStates.has(receipt.progress_code)||
  !Number.isFinite(Date.parse(receipt.recorded_at))||(receipt.match_satisfaction!==undefined&&(!Number.isInteger(receipt.match_satisfaction)||receipt.match_satisfaction<1||receipt.match_satisfaction>5)))return view;
 const found=view.history.find(row=>row.booking_id===receipt.booking_id&&row.state==="COMPLETED"&&row.consultation_state==="COMPLETED");
 if(!found||found.client_progress!==undefined||found.match_satisfaction!==undefined)return view;
 return {...view,history:view.history.map(row=>row===found?{...row,client_progress:receipt.progress_code,
  ...(receipt.match_satisfaction===undefined?{}:{match_satisfaction:receipt.match_satisfaction})}:row)};
}

export type ClientPersonalCheckIn = ClientPersonalCheckInInput & {
  recorded_at: string;
  idempotent: boolean;
};
export const personalProgressLabel: Record<ClientPersonalCheckInInput["progress_code"], string> = {
  IMPROVED: "Мне лучше", UNCHANGED: "Без изменений", WORSE: "Мне хуже", UNSURE: "Пока не могу оценить",
};

// The history is a navigation preference only; the consultation owner always
// revalidates the signed participant and provider-result proof.
export function personalConsultationMayOpen(booking:ClientPersonalBooking,history:boolean):boolean{
  return validConsultationBookingID(booking.booking_id)&&(history?booking.state==="COMPLETED"&&booking.consultation_state==="COMPLETED":booking.state==="CONFIRMED");
}

export type ConsultationPurchaseEntry = Omit<ClientPersonalBooking,"order_id"|"consultation_purchase"|"client_progress"|"match_satisfaction"> & {
 order_id:string;order_created_at:string;consultation_purchase:ConsultationPurchase;
};
export type ConsultationPurchasePage={identity_id:string;observed_at:string;items:ConsultationPurchaseEntry[];next_cursor?:string};
const purchaseUUID=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export function consultationPurchasesPath(after="",limit=20):string{
 if((after&&!purchaseUUID.test(after))||!Number.isInteger(limit)||limit<1||limit>50)throw Error("CONSULTATION_PURCHASE_PAGE_INVALID");
 const q=new URLSearchParams({limit:String(limit)});if(after)q.set("after",after);
 return "/v1/client/personal/consultation-purchases?"+q;
}
export function consultationPurchaseExactPath(bookingID:string):string{
 if(!purchaseUUID.test(bookingID))throw Error("CONSULTATION_PURCHASE_PAGE_INVALID");
 return "/v1/client/personal/consultation-purchases?"+new URLSearchParams({booking_id:bookingID});
}
export function requireConsultationPurchaseExact(raw:unknown,expectedIdentity:string,bookingID:string):ConsultationPurchaseEntry|null{
 if(!purchaseUUID.test(bookingID))throw Error("CONSULTATION_PURCHASE_PAGE_INVALID");
 const page=requireConsultationPurchasePage(raw,expectedIdentity,1);
 if(page.next_cursor!==undefined||page.items.length&&page.items[0].booking_id!==bookingID)throw Error("CONSULTATION_PURCHASE_PAGE_INVALID");
 return page.items[0]??null;
}
export function requireConsultationPurchasePage(raw:unknown,expectedIdentity:string,limit=20):ConsultationPurchasePage{
 const fail=()=>new Error("CONSULTATION_PURCHASE_PAGE_INVALID");
 if(!raw||typeof raw!=="object"||!purchaseUUID.test(expectedIdentity))throw fail();
 const page=raw as ConsultationPurchasePage;
 if(page.identity_id!==expectedIdentity)throw Error("CONSULTATION_PURCHASE_SESSION_CHANGED");
 if(typeof page.observed_at!=="string"||!Number.isFinite(Date.parse(page.observed_at))||!Array.isArray(page.items)||page.items.length>limit)throw fail();
 const orders=new Set<string>(),bookings=new Set<string>();let last=Infinity;
 for(const row of page.items){
  if(!validBooking(row)||!purchaseUUID.test(row.booking_id)||typeof row.order_id!=="string"||!purchaseUUID.test(row.order_id)||
   typeof row.order_created_at!=="string"||!Number.isFinite(Date.parse(row.order_created_at))||Date.parse(row.order_created_at)>last||
   !row.consultation_purchase||!validPurchase(row.consultation_purchase)||orders.has(row.order_id)||bookings.has(row.booking_id))throw fail();
  last=Date.parse(row.order_created_at);orders.add(row.order_id);bookings.add(row.booking_id);
 }
 if(page.next_cursor!==undefined&&(!purchaseUUID.test(page.next_cursor)||page.items.length!==limit||page.next_cursor!==page.items.at(-1)?.order_id))throw fail();
 return page;
}
// Payment is not entry authorization: the linked canonical consultation
// runtime must still verify identity, current readiness and provider evidence.
export function consultationPurchaseMayOpen(row:ConsultationPurchaseEntry):"ACTIVE"|"REVIEW"|null{
 const p=row.consultation_purchase;
 if(!p.payment_verified||p.requires_reconciliation)return null;
 if(personalConsultationMayOpen(row,true))return "REVIEW";
 return p.refund_state==="NOT_REQUESTED"&&personalConsultationMayOpen(row,false)?"ACTIVE":null;
}

export type ClientUpcomingPage={identity_id:string;as_of:string;items:ClientPersonalBooking[];next_cursor?:string};
export type ClientUpcomingExact={identity_id:string;as_of:string;item:ClientPersonalBooking|null};
export const upcomingPageEndpoint="/v1/client/personal/upcoming/confirmed-owner";
export const upcomingPagePath=(after="")=>upcomingPageEndpoint+(after?"?after="+encodeURIComponent(after):"");
export function upcomingBookingPath(id:string){
 if(!validConsultationBookingID(id))throw Error("PERSONAL_UPCOMING_INVALID");
 return "/v1/client/personal/upcoming/"+encodeURIComponent(id)+"/confirmed-owner";
}
function micros(value:string):string{return (value.match(/\.(\d{1,9})(?:Z|[+-]\d{2}:\d{2})$/)?.[1]??"").padEnd(9,"0").slice(3);}
function compareUpcoming(a:ClientPersonalBooking,b:ClientPersonalBooking):number{
 const d=Date.parse(a.starts_at)-Date.parse(b.starts_at);
 if(d!==0)return d;
 const x=micros(a.starts_at),y=micros(b.starts_at);
 if(x!==y)return x<y?-1:1;
 return a.booking_id===b.booking_id?0:a.booking_id<b.booking_id?-1:1;
}
// A continuation is a read of the existing personal owner, never a new
// history store. Reject inconsistent pages instead of silently hiding or
// duplicating bookings after a reschedule or an out-of-order response.
export function mergeHistoryPage(view:ClientPersonalView,page:ClientPersonalView,after:string):ClientPersonalView{
 if(view.identity_id!==page.identity_id)throw Object.assign(Error("PERSONAL_HISTORY_SESSION_CHANGED"),{status:403});
 if(!after||!view.history.length||after!==view.next_history_cursor||page.next_history_cursor===after||
  (page.next_history_cursor!==undefined&&(!page.next_history_cursor||page.next_history_cursor.length>200||!page.history.length)))throw Object.assign(Error("PERSONAL_HISTORY_CHANGED"),{status:409});
 const priorIDs=new Set(view.history.map(row=>row.booking_id));
 const last=view.history.at(-1),first=page.history[0];
 if((last&&first&&compareUpcoming(last,first)<=0)||page.history.some((row,i)=>
  !validConsultationBookingID(row.booking_id)||priorIDs.has(row.booking_id)||(i>0&&compareUpcoming(page.history[i-1],row)<=0))||
  new Set(page.history.map(row=>row.booking_id)).size!==page.history.length)throw Object.assign(Error("PERSONAL_HISTORY_CHANGED"),{status:409});
 return {...view,history:[...view.history,...page.history],next_history_cursor:page.next_history_cursor};
}
function upcomingActive(value:unknown,at:string):value is ClientPersonalBooking{
 return validBooking(value)&&validConsultationBookingID(value.booking_id)&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(value.state)&&
 (Date.parse(value.starts_at)>Date.parse(at)||Date.parse(value.starts_at)===Date.parse(at)&&micros(value.starts_at)>=micros(at));
}
export function requireUpcomingPage(raw:unknown,identity:string,after=""):ClientUpcomingPage{
 const v=record(raw);
 if(v.identity_id!==identity||!validConsultationBookingID(identity))throw Object.assign(Error("PERSONAL_UPCOMING_SESSION_CHANGED"),{status:403});
 const items=v.items;
 if(typeof v.as_of!=="string"||!Number.isFinite(Date.parse(v.as_of))||!Array.isArray(items)||items.length>30||
 !items.every(x=>upcomingActive(x,v.as_of as string))||new Set(items.map(x=>x.booking_id)).size!==items.length||
 items.some((x,i)=>i>0&&compareUpcoming(items[i-1],x)>=0)||
 (v.next_cursor!==undefined&&(typeof v.next_cursor!=="string"||v.next_cursor.length<1||v.next_cursor.length>200||v.next_cursor===after||items.length!==30)))throw Error("PERSONAL_UPCOMING_INVALID");
 return v as unknown as ClientUpcomingPage;
}
export function requireUpcomingBooking(raw:unknown,identity:string,id:string):ClientPersonalBooking|null{
 const v=record(raw);
 if(v.identity_id!==identity||!validConsultationBookingID(identity))throw Object.assign(Error("PERSONAL_UPCOMING_SESSION_CHANGED"),{status:403});
 if(typeof v.as_of!=="string"||!Number.isFinite(Date.parse(v.as_of))||!Object.hasOwn(v,"item")||
 (v.item!==null&&(!upcomingActive(v.item,v.as_of)||v.item.booking_id!==id)))throw Error("PERSONAL_UPCOMING_INVALID");
 return v.item as ClientPersonalBooking|null;
}
export function mergeUpcomingPage(view:ClientPersonalView,page:ClientUpcomingPage,after=view.next_upcoming_cursor??""):ClientPersonalView{
 if(view.identity_id!==page.identity_id)throw Object.assign(Error("PERSONAL_UPCOMING_SESSION_CHANGED"),{status:403});
 // An empty cursor is an authoritative fresh first page, including a legacy
 // snapshot whose old server omitted the continuation. Never retain stale rows.
 const byID=new Map((after?view.upcoming:[]).map(x=>[x.booking_id,x]));
 for(const item of page.items)byID.set(item.booking_id,item);
 return {...view,upcoming:[...byID.values()].sort(compareUpcoming),next_upcoming_cursor:page.next_cursor};
}
export function mergeUpcomingExact(view:ClientPersonalView,item:ClientPersonalBooking):ClientPersonalView{
 const rows=view.upcoming.filter(x=>x.booking_id!==item.booking_id);
 return {...view,upcoming:[...rows,item].sort(compareUpcoming)};
}


// Request history is a read-only projection of help-intents, not a medical
// record. Only the already supported status, topics and creation time cross
// this boundary; unknown extra fields never reach Web/native state.
const validRequestID=(x:unknown):x is string=>typeof x==="string"&&validConsultationBookingID(x);
function validPersonalRequest(x:unknown):x is ClientPersonalRequest{
 const r=x as Partial<ClientPersonalRequest>|null;
 return !!r&&validRequestID(r.id)&&(r.state==="DRAFT"||r.state==="CONFIRMED")&&Array.isArray(r.topics)&&r.topics.every(t=>typeof t==="string")&&typeof r.created_at==="string"&&Number.isFinite(Date.parse(r.created_at));
}
function compareRequests(a:ClientPersonalRequest,b:ClientPersonalRequest):number{
 const d=Date.parse(b.created_at)-Date.parse(a.created_at);if(d!==0)return d;
 const x=micros(a.created_at),y=micros(b.created_at);if(x!==y)return x>y?-1:1;
 return a.id===b.id?0:a.id>b.id?-1:1;
}
const requestMetadata=(r:ClientPersonalRequest):ClientPersonalRequest=>({id:r.id,state:r.state,topics:[...r.topics],created_at:r.created_at});
function requestPageItemsValid(items:unknown[],next:unknown,after=""):boolean{
 if(items.length>10||!items.every(validPersonalRequest)||new Set(items.map(x=>x.id)).size!==items.length||items.some((x,i)=>x.id===after||i>0&&compareRequests(items[i-1],x)>=0))return false;
 return next===undefined||validRequestID(next)&&items.length===10&&items.at(-1)?.id===next&&next!==after;
}
export type ClientRequestPage={identity_id:string;as_of:string;items:ClientPersonalRequest[];next_cursor?:string};
export function requestPagePath(after=""):string{
 if(after&&!validRequestID(after))throw Error("PERSONAL_REQUESTS_INVALID");
 return "/v1/client/personal/requests/confirmed-owner"+(after?"?after="+encodeURIComponent(after):"");
}
export function requireRequestPage(raw:unknown,owner:string,after=""):ClientRequestPage{
 const v=record(raw);
 if(v.identity_id!==owner||!validRequestID(owner))throw Object.assign(Error("PERSONAL_REQUESTS_SESSION_CHANGED"),{status:403});
 if(typeof v.as_of!=="string"||!Number.isFinite(Date.parse(v.as_of))||!Array.isArray(v.items)||!requestPageItemsValid(v.items,v.next_cursor,after))throw Error("PERSONAL_REQUESTS_INVALID");
 return {identity_id:owner,as_of:v.as_of,items:(v.items as ClientPersonalRequest[]).map(requestMetadata),next_cursor:v.next_cursor as string|undefined};
}
export function mergeRequestPage(view:ClientPersonalView,page:ClientRequestPage,after=""):ClientPersonalView{
 if(view.identity_id!==page.identity_id)throw Object.assign(Error("PERSONAL_REQUESTS_SESSION_CHANGED"),{status:403});
 if(after){
  const last=view.requests.at(-1),existing=new Set(view.requests.map(x=>x.id));
  if(view.next_request_cursor!==after||last?.id!==after||page.items.some(x=>existing.has(x.id)||compareRequests(last,x)>=0))throw Error("PERSONAL_REQUESTS_INVALID");
 }
 return {...view,requests:[...(after?view.requests:[]),...page.items.map(requestMetadata)],next_request_cursor:page.next_cursor};
}
