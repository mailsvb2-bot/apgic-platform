import type {
 PublicSpecialist,
 PublicBookableOfferList,
 PublicSpecialistDirectory as SpecialistDirectoryResponse,
} from "../../../packages/contracts/src/generated/apgic-v1.ts";
export type {PublicSpecialist,SpecialistDirectoryResponse};

import {
 decodePublicSpecialist, decodePublicSpecialistPage, decodePublicBookableOffers,
 PUBLIC_SPECIALIST_PAGE_SIZE, PUBLIC_SPECIALIST_MAX_OFFSET,
} from "../../../packages/contracts/src/public-marketplace.ts";

export async function fetchNativeSpecialistDirectory(baseURL:string,topic:string,signal?:AbortSignal,offset=0):Promise<SpecialistDirectoryResponse>{
 const origin=baseURL.replace(/\/$/,"");
 if(!Number.isSafeInteger(offset)||offset<0||offset>PUBLIC_SPECIALIST_MAX_OFFSET)throw new Error("SPECIALIST_DIRECTORY_INVALID");
 const params=new URLSearchParams({limit:String(PUBLIC_SPECIALIST_PAGE_SIZE),offset:String(offset)});
 if(topic)params.set("topic",topic);
 const response=await fetch(`${origin}/v1/specialists?${params.toString()}`,{
  method:"GET",headers:{accept:"application/json"},signal,cache:"no-store"});
 if(!response.ok)throw new Error(response.status===503?"SPECIALIST_DIRECTORY_UNAVAILABLE":"SPECIALIST_DIRECTORY_REJECTED");
 return decodePublicSpecialistPage(await response.json(),topic,offset);
}
export async function fetchNativePublicSpecialist(baseURL:string,id:string,signal?:AbortSignal):Promise<PublicSpecialist|null>{
 const response=await fetch(`${baseURL.replace(/\/$/,"")}/v1/specialists/${encodeURIComponent(id)}`,{
  method:"GET",headers:{accept:"application/json"},signal,cache:"no-store"});
 if(response.status===404)return null;
 if(!response.ok)throw new Error("SPECIALIST_PROFILE_UNAVAILABLE");
 return decodePublicSpecialist(await response.json(),id);
}

export async function fetchNativePublicOffers(baseURL:string,id:string,signal?:AbortSignal,publishedTopics?:readonly string[]):Promise<PublicBookableOfferList|null>{
 const response=await fetch(`${baseURL.replace(/\/$/,"")}/v1/specialists/${encodeURIComponent(id)}/offers`,{
  method:"GET",headers:{accept:"application/json"},signal,cache:"no-store"});
 if(response.status===404)return null;
 if(!response.ok)throw new Error("SPECIALIST_OFFERS_UNAVAILABLE");
 return decodePublicBookableOffers(await response.json(),id,publishedTopics);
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
