export type Hold = {id:string;booking_id:string;booking_state:string;expires_at:string;slot_id?:string;client_identity_id?:string};
export type WaitlistStatus = "WAITING"|"AVAILABLE"|"UNAVAILABLE"|"EXPIRED"|"RESERVED"|"TRANSFERRED";
export const waitlistNoticeLabels={
 REGISTERED:"Уведомление зарегистрировано, отправка не подтверждена.",
 NO_VERIFIED_EMAIL:"Нет подтверждённой электронной почты для уведомлений.",
 QUEUED:"Уведомление ожидает отправки.",
 DISPATCH_UNCONFIRMED:"Отправка начата; результат не подтверждён.",
 SENT:"Уведомление принято почтовым сервисом; доставка не подтверждена.",
 DELIVERED:"Доставка уведомления подтверждена.",
 SUPPRESSED:"Отправка уведомления подавлена."
} as const;
export type WaitlistNoticeEvidence={notice_id:string;episode_at:string;state:keyof typeof waitlistNoticeLabels};
export type Entry = {
  request:{id:string;mode:"SPECIFIC"|"EARLIER";before:string;help_intent_id?:string;specialist_id?:string;booking_id?:string;rescheduled?:boolean;availability_notified_at?:string;availability_notice?:WaitlistNoticeEvidence};
  status?:WaitlistStatus;
  specialist_name?:string;
  candidates:{slot:{id:string;starts_at:string};price_minor:number;currency:string;display_name:string}[];
  hold?:Hold;
};

export function validHold(h:unknown):h is Hold{
  if(!h||typeof h!=="object")return false;
  const v=h as Hold;
  return typeof v.id==="string"&&!!v.id&&typeof v.booking_id==="string"&&!!v.booking_id&&
    ["HELD","PENDING_PAYMENT","CONFIRMED"].includes(v.booking_state)&&Number.isFinite(Date.parse(v.expires_at))&&
    (v.slot_id===undefined||(typeof v.slot_id==="string"&&!!v.slot_id))&&
    (v.client_identity_id===undefined||(typeof v.client_identity_id==="string"&&!!v.client_identity_id));
}

function validAvailabilityNotice(request:Entry["request"]):boolean{
 const evidence=request.availability_notice;
 if(request.availability_notified_at!==undefined&&!Number.isFinite(Date.parse(request.availability_notified_at)))return false;
 if(evidence===undefined)return true;
 return !!evidence&&typeof evidence==="object"&&Object.keys(evidence).length===3&&
 typeof evidence.notice_id==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(evidence.notice_id)&&
 typeof evidence.episode_at==="string"&&evidence.episode_at===request.availability_notified_at&&
 Number.isFinite(Date.parse(evidence.episode_at))&&typeof evidence.state==="string"&&Object.hasOwn(waitlistNoticeLabels,evidence.state);
}
export function waitlistNoticeText(entry:Entry):string|null{
 if(!validAvailabilityNotice(entry.request))return null;
 const n=entry.request.availability_notice;
 if(!n)return null;
 return waitlistNoticeLabels[n.state]+(waitlistStatus(entry)==="AVAILABLE"?"":" Это последнее уведомление; сейчас предложения нет или запись уже обработана.");
}
export function validEntries(value:unknown,expectedIdentity?:string):value is {identity_id?:string;entries:Entry[]}{
  if(!value||typeof value!=="object")return false;
  const reply=value as {identity_id?:string;entries?:Entry[]};
 if(expectedIdentity!==undefined&&reply.identity_id!==expectedIdentity)return false;
 const entries=reply.entries;
  if(!Array.isArray(entries)||!entries.every(e=>e&&e.request&&typeof e.request.id==="string"&&!!e.request.id&&
    ["SPECIFIC","EARLIER"].includes(e.request.mode)&&Number.isFinite(Date.parse(e.request.before))&&validAvailabilityNotice(e.request)&&
    Array.isArray(e.candidates)&&e.candidates.every(c=>c&&c.slot&&typeof c.slot.id==="string"&&!!c.slot.id&&
      Number.isFinite(Date.parse(c.slot.starts_at))&&Number.isSafeInteger(c.price_minor)&&c.price_minor>0&&
      c.currency==="RUB"&&typeof c.display_name==="string")&&(!e.hold||validHold(e.hold))&&
    (e.specialist_name===undefined||(typeof e.specialist_name==="string"&&!!e.specialist_name))&&
    (e.status===undefined||(
      ["WAITING","AVAILABLE","UNAVAILABLE","EXPIRED","RESERVED","TRANSFERRED"].includes(e.status)&&
      (e.status==="AVAILABLE")===(e.candidates.length>0)&&
      (e.status==="RESERVED")===!!e.hold&&
      (e.status==="TRANSFERRED")===!!e.request.rescheduled
    ))))return false;
  return new Set(entries.map(e=>e.request.id)).size===entries.length;
}

// Old servers may omit the projection fields. Do not invent a reservation or
// suggest accepting an expired offer during a rolling upgrade.
export function waitlistStatus(entry:Entry, now=Date.now()):WaitlistStatus{
  if(entry.request.rescheduled)return "TRANSFERRED";
  if(entry.hold)return "RESERVED";
  if(Date.parse(entry.request.before)<=now)return "EXPIRED";
  return entry.status??(entry.candidates.length?"AVAILABLE":"WAITING");
}

// Preserve the existing canonical demand-owner limit of 90 days. The UI
// accepts any positive whole-minute duration within that limit, including
// hour-only or mixed durations; days are elapsed 24-hour periods.
export type SpecificWaitlistDuration = {days:string;hours:string;minutes:string};
export const defaultSpecificWaitlistDuration:SpecificWaitlistDuration={days:"14",hours:"0",minutes:"0"};
export function specificWaitlistMinutes(duration:SpecificWaitlistDuration|number):number{
  const values=typeof duration==="number"?[String(duration),"0","0"]:[duration.days,duration.hours,duration.minutes];
  const parts=values.map(value=>{if(!/^\d+$/.test(value))throw new Error("WAITLIST_INVALID");const n=Number(value);if(!Number.isSafeInteger(n))throw new Error("WAITLIST_INVALID");return n;});
  const minutes=parts[0]*1440+parts[1]*60+parts[2];
  if(!Number.isSafeInteger(minutes)||minutes<=0||minutes>90*1440)throw new Error("WAITLIST_INVALID");
  return minutes;
}
export function validSpecificWaitlistDuration(duration:SpecificWaitlistDuration):boolean{
  try{specificWaitlistMinutes(duration);return true;}catch{return false;}
}
export function specificWaitlistPreference(intentID:string,specialistID:string,duration:SpecificWaitlistDuration|number,now=Date.now()){
  if(!intentID||!specialistID||!Number.isFinite(now))throw new Error("WAITLIST_INVALID");
  const before=new Date(now+specificWaitlistMinutes(duration)*60000);
  if(!Number.isFinite(before.getTime())||before.getUTCFullYear()<1||before.getUTCFullYear()>9999)throw new Error("WAITLIST_INVALID");
  return {mode:"SPECIFIC" as const,help_intent_id:intentID,specialist_id:specialistID,before:before.toISOString()};
}
export function confirmedSpecificWaitlistPreference(value:unknown,expected:ReturnType<typeof specificWaitlistPreference>):boolean{
  if(!value||typeof value!=="object")return false;
  const receipt=value as Record<string,unknown>;
  return typeof receipt.id==="string"&&!!receipt.id&&receipt.mode===expected.mode&&
    receipt.specialist_id===expected.specialist_id&&receipt.help_intent_id===expected.help_intent_id&&
    typeof receipt.before==="string"&&exactWaitlistInstant(receipt.before,expected.before);
}

type WaitlistRequest = (path:string,method?:string,body?:unknown)=>Promise<unknown>;

export type WaitlistPreference = ReturnType<typeof specificWaitlistPreference> |
 {mode:"EARLIER";booking_id:string;before:string};
export function earlierWaitlistPreference(bookingID:string,startsAt:string):WaitlistPreference{
 if(!bookingID||!Number.isFinite(Date.parse(startsAt)))throw new Error("WAITLIST_INVALID");
 return {mode:"EARLIER",booking_id:bookingID,before:startsAt};
}
// Retain the canonical timestamp's sub-millisecond digits as well as its
// timezone-adjusted epoch: Date.parse alone silently rounds those digits.
function exactWaitlistInstant(a:string,b:string):boolean{
 const frac=(v:string)=>((v.match(/\.(\d{1,9})(?:Z|[+-]\d{2}:\d{2})$/i)?.[1]??"")+"000000000").slice(3,9);
 return Number.isFinite(Date.parse(a))&&Date.parse(a)===Date.parse(b)&&frac(a)===frac(b);
}
function preferenceMatches(value:unknown,expected:WaitlistPreference):boolean{
 if(expected.mode==="SPECIFIC")return confirmedSpecificWaitlistPreference(value,expected);
 if(!value||typeof value!=="object")return false;
 const r=value as Record<string,unknown>;
 return typeof r.id==="string"&&!!r.id&&r.mode==="EARLIER"&&r.booking_id===expected.booking_id&&
    typeof r.before==="string"&&exactWaitlistInstant(r.before,expected.before)&&r.rescheduled!==true;
}
function assertWaitlistContext(current:()=>boolean,identity:string){
 if(!current()||!identity)throw new Error("WAITLIST_CONTEXT_CHANGED");
}
function uncertainWaitlistFailure(error:unknown):boolean{
 const status=(error as {status?:unknown}|null)?.status;
 return typeof status!=="number"||status>=500;
}
async function exactWaitlistRead(request:WaitlistRequest,current:()=>boolean,identity:string){
 assertWaitlistContext(current,identity);
 const result=await request("/v1/client/waitlist");
 assertWaitlistContext(current,identity);
 if(!validEntries(result,identity))throw new Error("WAITLIST_READBACK_INVALID");
 return result.entries;
}
// A mutation is attempted once per explicit command. A lost acknowledgement
// may prove only the current signed preference; it may never trigger a POST.
export async function saveWaitlistPreference(request:WaitlistRequest,expected:WaitlistPreference,current:()=>boolean,identity:string,write=true){
 assertWaitlistContext(current,identity);
 let receiptID:string|undefined;
 if(write){
  let receipt:unknown;
  let received=false;
  try{
   receipt=await request("/v1/client/waitlist","POST",expected);
   received=true;
  }catch(error){assertWaitlistContext(current,identity);if(!uncertainWaitlistFailure(error))throw error;}
  assertWaitlistContext(current,identity);
  if(received){
   if(!preferenceMatches(receipt,expected))throw new Error("WAITLIST_RECEIPT_INVALID");
   receiptID=(receipt as {id:string}).id;
  }
 }
 const entries=await exactWaitlistRead(request,current,identity);
 const matches=entries.filter(e=>preferenceMatches(e.request,expected));
 if(matches.length!==1||(receiptID!==undefined&&matches[0].request.id!==receiptID))throw new Error("WAITLIST_PREFERENCE_UNCONFIRMED");
 return {entry:matches[0],entries};
}
// A previously expired specific request can be resumed from its own history.
// Keep the original confirmed intent and specialist; the existing preference
// owner updates that row and the shared readback confirms the new deadline.
export function canRenewExpiredSpecificWaitlist(entry:Entry,now=Date.now()):boolean{
 return entry.request.mode==="SPECIFIC"&&!entry.hold&&!entry.request.rescheduled&&
  waitlistStatus(entry,now)==="EXPIRED"&&!!entry.request.help_intent_id&&!!entry.request.specialist_id&&
  typeof entry.specialist_name==="string"&&!!entry.specialist_name;
}
export async function renewExpiredSpecificWaitlist(request:WaitlistRequest,entry:Entry,duration:SpecificWaitlistDuration|number,current:()=>boolean,identity:string,now=Date.now()){
 if(!canRenewExpiredSpecificWaitlist(entry,now))throw new Error("WAITLIST_RENEWAL_UNAVAILABLE");
 const preference=specificWaitlistPreference(entry.request.help_intent_id!,entry.request.specialist_id!,duration,now);
 const result=await saveWaitlistPreference(request,preference,current,identity);
 if(result.entry.request.id!==entry.request.id)throw new Error("WAITLIST_RENEWAL_UNCONFIRMED");
 return result;
}
// A missing record is a valid current result, including after a lost DELETE.
// The canonical booking/hold is never changed by withdrawing a preference.
export async function withdrawWaitlistPreference(request:WaitlistRequest,id:string,current:()=>boolean,identity:string){
 assertWaitlistContext(current,identity);
 if(!id)throw new Error("WAITLIST_INVALID");
 try{await request("/v1/client/waitlist/"+encodeURIComponent(id),"DELETE");}
 catch(error){assertWaitlistContext(current,identity);if(!uncertainWaitlistFailure(error)&&(error as {status?:number})?.status!==404)throw error;}
 const entries=await exactWaitlistRead(request,current,identity);
 if(entries.some(entry=>entry.request.id===id))throw new Error("WAITLIST_WITHDRAWAL_UNCONFIRMED");
 return entries;
}

function specificReceipt(value:unknown, slotID:string):value is Hold&{slot_id:string}{
  return validHold(value)&&value.slot_id===slotID;
}

// The existing waitlist/booking owners are the only authority. A successful
// POST alone is not proof of durable reservation; read the signed projection
// and bind it to the exact selected request, slot, hold, and booking. Never
// silently retry a mutation after an uncertain response.
export async function readSpecificWaitlistHold(request:WaitlistRequest, waitlistID:string, expected:Hold, current:()=>boolean,expectedIdentity?:string){
  if(!current()||!expected.slot_id)throw new Error("WAITLIST_CONTEXT_CHANGED");
  const result=await request("/v1/client/waitlist");
  if(!current())throw new Error("WAITLIST_CONTEXT_CHANGED");
  if(!validEntries(result,expectedIdentity))throw new Error("WAITLIST_READBACK_INVALID");
  const entry=result.entries.find(e=>e.request.id===waitlistID&&e.request.mode==="SPECIFIC");
  const fresh=entry?.hold;
  const progress=["HELD","PENDING_PAYMENT","CONFIRMED"];
  if(!specificReceipt(fresh,expected.slot_id)||fresh.id!==expected.id||fresh.booking_id!==expected.booking_id||
      progress.indexOf(fresh.booking_state)<progress.indexOf(expected.booking_state)||
      (fresh.booking_state==="HELD"&&Date.parse(fresh.expires_at)<=Date.now())){
    throw new Error("WAITLIST_READBACK_INVALID");
  }
  return {hold:fresh,entries:result.entries};
}

export async function confirmSpecificWaitlistHold(request:WaitlistRequest,waitlistID:string,slotID:string,current:()=>boolean,expectedIdentity?:string){
  if(!current()||!waitlistID||!slotID)throw new Error("WAITLIST_CONTEXT_CHANGED");
  let receipt:unknown;
  try {
    receipt=await request("/v1/client/waitlist/"+encodeURIComponent(waitlistID)+"/accept","POST",{slot_id:slotID});
  } catch(error) {
    if(!current())throw new Error("WAITLIST_CONTEXT_CHANGED");
    // Only an uncertain response may have committed; never recover a
    // definite rejection or an old unsigned projection. The existing
    // Waitlist owner binds a hold to this exact request, identity and slot.
    if(!expectedIdentity||(!uncertainWaitlistFailure(error)&&(error as {status?:number})?.status!==408))throw error;
    const entries=await exactWaitlistRead(request,current,expectedIdentity);
    const entry=entries.find(e=>e.request.id===waitlistID&&e.request.mode==="SPECIFIC");
    const fresh=entry?.hold;
    if(entry?.status!=="RESERVED"||!specificReceipt(fresh,slotID)||fresh.client_identity_id!==expectedIdentity||
      (fresh.booking_state==="HELD"&&Date.parse(fresh.expires_at)<=Date.now()))throw new Error("WAITLIST_READBACK_INVALID");
    return {hold:fresh,entries};
  }
  if(!current())throw new Error("WAITLIST_CONTEXT_CHANGED");
  if(!specificReceipt(receipt,slotID))throw new Error("WAITLIST_RECEIPT_INVALID");
  return readSpecificWaitlistHold(request,waitlistID,receipt,current,expectedIdentity);
}
