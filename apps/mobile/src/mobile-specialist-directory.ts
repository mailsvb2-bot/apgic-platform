import type {
 PublicSpecialist,
 PublicBookableOfferList,
 PublicSpecialistDirectory as SpecialistDirectoryResponse,
} from "../../../packages/contracts/src/generated/apgic-v1.ts";
export type {PublicSpecialist,SpecialistDirectoryResponse};

function isProfile(value:unknown):value is PublicSpecialist{
 if(!value||typeof value!=="object")return false;
 const p=value as Partial<PublicSpecialist>;
 return typeof p.id==="string"&&typeof p.display_name==="string"&&typeof p.profession_code==="string"&&
  typeof p.headline==="string"&&typeof p.about==="string"&&typeof p.experience_years==="number"&&
  Array.isArray(p.published_topics)&&p.published_topics.length>0&&
  p.published_topics.every(topic=>typeof topic==="string")&&
  Array.isArray(p.languages)&&Array.isArray(p.limitations) &&
  typeof p.verified_review_count==="number"&&Number.isSafeInteger(p.verified_review_count)&&p.verified_review_count>=0&&
  (p.verified_review_count<5 ? p.verified_rating===undefined :
   typeof p.verified_rating==="number"&&Number.isFinite(p.verified_rating)&&p.verified_rating>=1&&p.verified_rating<=5) &&
  !("identity_id" in p)&&!("evidence_refs" in p)&&!("reviewer_ref" in p);
}
export async function fetchNativeSpecialistDirectory(baseURL:string,topic:string,signal?:AbortSignal):Promise<SpecialistDirectoryResponse>{
 const origin=baseURL.replace(/\/$/,"");
 const params=new URLSearchParams({limit:"10",offset:"0"});
 if(topic)params.set("topic",topic);
 const response=await fetch(`${origin}/v1/specialists?${params.toString()}`,{
  method:"GET",headers:{accept:"application/json"},signal,cache:"no-store"});
 if(!response.ok)throw new Error(response.status===503?"SPECIALIST_DIRECTORY_UNAVAILABLE":"SPECIALIST_DIRECTORY_REJECTED");
 const raw:unknown=await response.json();
 if(!raw||typeof raw!=="object")throw new Error("SPECIALIST_DIRECTORY_INVALID");
 const directory=raw as Partial<SpecialistDirectoryResponse>;
 if(!Array.isArray(directory.profiles)||!directory.profiles.every(isProfile)||
    directory.policy_version!=="qualification-v1"||directory.sort!=="DISPLAY_NAME_ASC")throw new Error("SPECIALIST_DIRECTORY_INVALID");
 return directory as SpecialistDirectoryResponse;
}
export async function fetchNativePublicSpecialist(baseURL:string,id:string,signal?:AbortSignal):Promise<PublicSpecialist|null>{
 const response=await fetch(`${baseURL.replace(/\/$/,"")}/v1/specialists/${encodeURIComponent(id)}`,{
  method:"GET",headers:{accept:"application/json"},signal,cache:"no-store"});
 if(response.status===404)return null;
 if(!response.ok)throw new Error("SPECIALIST_PROFILE_UNAVAILABLE");
 const raw:unknown=await response.json();
 if(!isProfile(raw)||raw.id!==id)throw new Error("SPECIALIST_PROFILE_INVALID");
 return raw;
}

export async function fetchNativePublicOffers(baseURL:string,id:string,signal?:AbortSignal):Promise<PublicBookableOfferList|null>{
 const response=await fetch(`${baseURL.replace(/\/$/,"")}/v1/specialists/${encodeURIComponent(id)}/offers`,{
  method:"GET",headers:{accept:"application/json"},signal,cache:"no-store"});
 if(response.status===404)return null;
 if(!response.ok)throw new Error("SPECIALIST_OFFERS_UNAVAILABLE");
 const raw:unknown=await response.json();
 if(!raw || typeof raw!=="object")throw new Error("SPECIALIST_OFFERS_INVALID");
 const list=raw as Partial<PublicBookableOfferList>;
 if(list.specialist_id!==id || list.availability_rule!=="CURRENT_ELIGIBLE_UNHELD_SLOTS"||
    !Array.isArray(list.offers) || list.offers.some(offer=>!offer||!offer.id||
     offer.currency!=="RUB"||!Number.isSafeInteger(offer.price_minor) ||offer.price_minor<=0||
     !Array.isArray(offer.slots)||offer.slots.length===0||
     offer.slots.some(slot=>!slot.slot_id|| !Number.isFinite(Date.parse(slot.starts_at))||
      !Number.isFinite(Date.parse(slot.ends_at))||Date.parse(slot.ends_at)<=Date.parse(slot.starts_at)))) {
  throw new Error("SPECIALIST_OFFERS_INVALID");
 }
 return list as PublicBookableOfferList;
}

/**
 * A marketplace selection is only a navigation preference; the confirmed
 * HelpIntent + current offer qualification + canonical booking hold remain
 * mandatory. Identifiers MUST be canonical UUIDs (not arbitrary URLs).
 */
export function specialistBookingHandoffURL(origin:string,specialistID:string,offerID?:string):string{
 const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
 if(!uuid.test(specialistID)|| (offerID!==undefined && !uuid.test(offerID)))throw new Error("SPECIALIST_HANDOFF_INVALID");
 const params=new URLSearchParams({specialist_id:specialistID});
 if(offerID)params.set("offer_id",offerID);
 return `${origin.replace(/\/$/,"")}/?${params.toString()}#start`;
}

/** Only a fresh server-owned receipt for the exact requested slot can open checkout. */
export async function reserveNativePublicSlot(
 session:{baseURL:string;sessionCookie?:string},intentID:string,slotID:string,clientIdentityID:string,current:()=>boolean,send:typeof fetch=fetch,
):Promise<import("../../../packages/contracts/src/generated/apgic-v1.ts").SlotHold>{
 if(!current()||!intentID||!slotID||!clientIdentityID)throw new Error("Сеанс записи изменился.");
 const url=new URL("/v1/slot-holds",session.baseURL);
 if(url.protocol!=="https:"&&!(url.protocol==="http:"&&["localhost","127.0.0.1","[::1]"].includes(url.hostname)))
  throw new Error("Недопустимый адрес записи.");
 const response=await send(url.toString(),{method:"POST",credentials:"include",cache:"no-store",
  headers:{"Content-Type":"application/json",...(session.sessionCookie?{Cookie:session.sessionCookie}:{})},
  body:JSON.stringify({help_intent_id:intentID,slot_id:slotID})});
 if(!current())throw new Error("Сеанс записи изменился.");
 if(!response.ok)throw new Error(response.status===401||response.status===403?"Войдите в аккаунт APGIC.":"Не удалось удержать время.");
 const fresh=await response.json();
 if(!current())throw new Error("Сеанс записи изменился.");
 if(!fresh||typeof fresh.id!=="string"||!fresh.id||typeof fresh.booking_id!=="string"||!fresh.booking_id||
    fresh.client_identity_id!==clientIdentityID||fresh.slot_id!==slotID||
    fresh.state!=="ACTIVE"||fresh.booking_state!=="HELD"||!(Date.parse(fresh.expires_at)>Date.now()))
  throw new Error("Резерв не подтверждён.");
 return fresh;
}
