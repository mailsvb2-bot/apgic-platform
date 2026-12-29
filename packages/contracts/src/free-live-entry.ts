import {validLiveSeatID} from "./live-event-seat.ts";
import type {LiveRegistration} from "./r9-live-events.ts";

export type FreeLiveEntryScope = {eventID:string;registrationID:string;identity:string};
export type FreeLiveEntryGrant = {join_url:string;expires_at:string};

// A fresh canonical registration is required before and after the provider
// request. Eligibility is not a ticket; a paid registration is never admitted.
export function requireFreeLiveEntryRegistration(scope:FreeLiveEntryScope,reg:LiveRegistration|null):void {
 if(!validLiveSeatID(scope.eventID)||!validLiveSeatID(scope.registrationID)||!validLiveSeatID(scope.identity)||
  !reg||reg.event_id!==scope.eventID||reg.id!==scope.registrationID||reg.identity_id!==scope.identity||
  reg.payment_verified===true||reg.state!=="REGISTERED"||!["PUBLISHED","LIVE"].includes(reg.event_state??""))throw new Error("LIVE_FREE_ENTRY_UNAVAILABLE");
}
export function requireLiveEntryGrant(value:unknown,role:"attendee"|"host",now=Date.now()):FreeLiveEntryGrant {
 if(!value||typeof value!=="object")throw new Error("LIVE_FREE_ENTRY_INVALID");
 const row=value as Record<string,unknown>;
 if(row.role!==role||typeof row.join_url!=="string"||typeof row.expires_at!=="string")throw new Error("LIVE_FREE_ENTRY_INVALID");
 let url:URL;try{url=new URL(row.join_url);}catch{throw new Error("LIVE_FREE_ENTRY_INVALID");}
 const expiry=Date.parse(row.expires_at),fragment=new URLSearchParams(url.hash.slice(1));
 if(url.protocol!=="https:"||url.username||url.password||fragment.getAll("ucr_join").length!==1||!fragment.get("ucr_join")||
  !Number.isFinite(expiry)||expiry<=now||expiry>now+5*60_000)throw new Error("LIVE_FREE_ENTRY_INVALID");
 return {join_url:url.toString(),expires_at:row.expires_at};
}
export function requireFreeLiveEntryGrant(value:unknown,now=Date.now()):FreeLiveEntryGrant {return requireLiveEntryGrant(value,"attendee",now);}
export async function requestVerifiedFreeLiveEntry(scope:FreeLiveEntryScope,current:()=>boolean,readRegistration:()=>Promise<LiveRegistration|null>,requestGrant:()=>Promise<unknown>):Promise<FreeLiveEntryGrant>{
 const verify=async()=>{if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");requireFreeLiveEntryRegistration(scope,await readRegistration());if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");};
 await verify();
 const grant=requireFreeLiveEntryGrant(await requestGrant());
 await verify();
 if(Date.parse(grant.expires_at)<=Date.now())throw new Error("LIVE_FREE_ENTRY_UNAVAILABLE");
 return grant;
}
