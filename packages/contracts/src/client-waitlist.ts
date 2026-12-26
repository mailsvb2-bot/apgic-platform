export type Hold = {id:string;booking_id:string;booking_state:string;expires_at:string;slot_id?:string};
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
  request:{id:string;mode:"SPECIFIC"|"EARLIER";before:string;booking_id?:string;rescheduled?:boolean;availability_notified_at?:string;availability_notice?:WaitlistNoticeEvidence};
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
    (v.slot_id===undefined||(typeof v.slot_id==="string"&&!!v.slot_id));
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

export const specificWaitlistDays = [7,14,30] as const;
export type SpecificWaitlistDays = typeof specificWaitlistDays[number];
export function specificWaitlistPreference(intentID:string,specialistID:string,days:SpecificWaitlistDays,now=Date.now()){
  if(!intentID||!specialistID||!specificWaitlistDays.includes(days))throw new Error("WAITLIST_INVALID");
  return {mode:"SPECIFIC" as const,help_intent_id:intentID,specialist_id:specialistID,before:new Date(now+days*86400000).toISOString()};
}
export function confirmedSpecificWaitlistPreference(value:unknown,expected:ReturnType<typeof specificWaitlistPreference>):boolean{
  if(!value||typeof value!=="object")return false;
  const receipt=value as Record<string,unknown>;
  return typeof receipt.id==="string"&&!!receipt.id&&receipt.mode===expected.mode&&
    receipt.specialist_id===expected.specialist_id&&receipt.help_intent_id===expected.help_intent_id&&
    typeof receipt.before==="string"&&Date.parse(receipt.before)===Date.parse(expected.before);
}

type WaitlistRequest = (path:string,method?:string,body?:unknown)=>Promise<unknown>;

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
  const receipt=await request("/v1/client/waitlist/"+encodeURIComponent(waitlistID)+"/accept","POST",{slot_id:slotID});
  if(!current())throw new Error("WAITLIST_CONTEXT_CHANGED");
  if(!specificReceipt(receipt,slotID))throw new Error("WAITLIST_RECEIPT_INVALID");
  return readSpecificWaitlistHold(request,waitlistID,receipt,current,expectedIdentity);
}
