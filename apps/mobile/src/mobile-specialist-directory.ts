import {exactHoldSelection,confirmExactHold} from "../../../packages/contracts/src/exact-slot-hold.ts";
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
 session:{baseURL:string;sessionCookie?:string},intentID:string,slotID:string,clientIdentityID:string,offerID:string,current:()=>boolean,send:typeof fetch=fetch,readOnly=false,
):Promise<import("../../../packages/contracts/src/exact-slot-hold.ts").ExactHoldReceipt>{
 if(!current())throw new Error("Сеанс записи изменился.");
 const origin=new URL(session.baseURL);
 if(origin.protocol!=="https:"&&!(origin.protocol==="http:"&&["localhost","127.0.0.1","[::1]"].includes(origin.hostname)))
  throw new Error("Недопустимый адрес записи.");
 return confirmExactHold(exactHoldSelection(clientIdentityID,intentID,slotID,offerID),async(path,body,headers)=>{
  const controller=new AbortController();
  const timer=setTimeout(()=>controller.abort(),15000);
  try {const response=await send(new URL(path,origin).toString(),{method:body===undefined?"GET":"POST",credentials:"include",cache:"no-store",redirect:"error",signal:controller.signal,
   headers:{"Content-Type":"application/json",...headers,...(session.sessionCookie?{Cookie:session.sessionCookie}:{})},
   body:body===undefined?undefined:JSON.stringify(body)});
  if(!response.ok)throw Object.assign(Error(response.status===401||response.status===403?"Войдите в аккаунт APGIC.":"Не удалось удержать время."),{status:response.status});
  return await response.json();
  }finally{clearTimeout(timer);}
 },current,readOnly);
}
